// Package registry is the coordinator's built-in image registry: the small
// part of the OCI distribution API that `docker push` and `docker pull`
// use, with blobs and manifests on disk. One machine builds a project's
// image and pushes it; the others pull it instead of building it again.
//
// It is written here rather than taken from go-containerregistry's
// pkg/registry because that handler keeps every upload in memory until it
// finishes (a multi-GB layer would sit in the coordinator's RAM) and keeps
// manifests in memory too. This one streams uploads to disk.
//
// Tags carry the architecture they were built for ("<hash>-amd64"), and a
// manifest pushed under such a tag must be for that architecture, so a
// machine never pulls an image of the wrong one.
package registry

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"takt.now/takt/internal/paths"
)

// Server serves /v2/ from Dir.
type Server struct {
	Dir string
	// Auth names the machine a request comes from, or "" to refuse it.
	Auth func(r *http.Request) string
	// OnUse is told when a machine pushes or pulls a tag (for warmth).
	OnUse func(machine, repo, tag string, pushed bool)
	// OnRemove is told when garbage collection drops a tag.
	OnRemove func(repo, tag string)
	// KeepPerArch is how many tags of each repository and architecture
	// garbage collection keeps, newest first (default 3).
	KeepPerArch int
	// InUse lists the builds (tags without their architecture, see
	// TagBuild) of each repository that a queued or running job names:
	// garbage collection keeps their tags whatever their age. When it
	// fails, garbage collection drops no tag that round.
	InUse func() (map[string]map[string]bool, error)
	// KeepRecent keeps every tag pushed this recently, so a push racing
	// the submit of a job that needs it isn't collected (default
	// RecentGrace).
	KeepRecent time.Duration
	// MinFreeBytes refuses new uploads when the disk holding Dir has less
	// free: workers then keep their own build (default a tenth of the
	// disk, at most 50 GB).
	MinFreeBytes uint64
	// FreeBytes and SizeBytes report free space on Dir's disk and its
	// size; tests replace them.
	FreeBytes func(dir string) (uint64, bool)
	SizeBytes func(dir string) (uint64, bool)

	gcMu sync.Mutex
	mu   sync.Mutex // tags
}

// Archs are the architectures a tag may name.
var Archs = []string{"amd64", "arm64"}

// TagArch is the architecture a tag names ("<hash>-arm64"), or "".
func TagArch(tag string) string {
	for _, a := range Archs {
		if strings.HasSuffix(tag, "-"+a) {
			return a
		}
	}
	return ""
}

// TagBuild is a tag without its architecture ("<hash>"): one build's inputs.
func TagBuild(tag string) string {
	if a := TagArch(tag); a != "" {
		return strings.TrimSuffix(tag, "-"+a)
	}
	return tag
}

// CacheTag names the newest build of one Dockerfile and target for arch
// ("cache-<key>-arm64"): a worker building a new version of that image
// takes the layers that didn't change from it. It is a second name for an
// image pushed under its build's tag, so it never counts as a build of its
// own: not for warmth, nor for the tags garbage collection keeps.
func CacheTag(key, arch string) string { return cachePrefix + key + "-" + arch }

const cachePrefix = "cache-"

func isCacheTag(tag string) bool { return strings.HasPrefix(tag, cachePrefix) }

// RecentGrace is how long garbage collection keeps a freshly pushed tag
// by default, whatever else it would drop.
const RecentGrace = 30 * time.Minute

var (
	nameRe   = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$`)
	tagRe    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	digestRe = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	uuidRe   = regexp.MustCompile(`^[a-f0-9]{32}$`)
)

// staleAfter protects blobs and manifests from garbage collection while a
// push that uploads them first and tags them last is still under way.
const staleAfter = time.Hour

func (s *Server) blobPath(digest string) string {
	return filepath.Join(s.Dir, "blobs", "sha256", strings.TrimPrefix(digest, "sha256:"))
}
func (s *Server) manifestPath(digest string) string {
	return filepath.Join(s.Dir, "manifests", "sha256", strings.TrimPrefix(digest, "sha256:"))
}
func (s *Server) tagPath(repo, tag string) string {
	return filepath.Join(s.Dir, "repos", filepath.FromSlash(repo), "_tags", tag)
}
func (s *Server) uploadPath(id string) string { return filepath.Join(s.Dir, "uploads", id) }

func fail(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"code": code, "message": msg}}})
}

// ServeHTTP answers /v2/ requests.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
	machine := ""
	if s.Auth != nil {
		machine = s.Auth(r)
	}
	if machine == "" {
		fail(w, http.StatusUnauthorized, "UNAUTHORIZED", "this registry is for joined Takt workers")
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/v2")
	if p == "/" || p == "" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
		return
	}
	p = strings.Trim(p, "/")
	// <name>/blobs/uploads/[id], <name>/blobs/<digest>, <name>/manifests/<ref>, <name>/tags/list
	parts := strings.Split(p, "/")
	n := len(parts)
	switch {
	case n >= 3 && parts[n-2] == "blobs" && parts[n-1] == "uploads":
		s.startUpload(w, r, strings.Join(parts[:n-2], "/"))
	case n >= 4 && parts[n-3] == "blobs" && parts[n-2] == "uploads":
		s.upload(w, r, strings.Join(parts[:n-3], "/"), parts[n-1])
	case n >= 3 && parts[n-2] == "blobs":
		s.blob(w, r, strings.Join(parts[:n-2], "/"), parts[n-1])
	case n >= 3 && parts[n-2] == "manifests":
		s.manifest(w, r, machine, strings.Join(parts[:n-2], "/"), parts[n-1])
	case n >= 3 && parts[n-2] == "tags" && parts[n-1] == "list":
		s.tagsList(w, r, strings.Join(parts[:n-2], "/"))
	default:
		fail(w, http.StatusNotFound, "NAME_UNKNOWN", "no such endpoint")
	}
}

func (s *Server) blob(w http.ResponseWriter, r *http.Request, repo, digest string) {
	if !nameRe.MatchString(repo) || !digestRe.MatchString(digest) {
		fail(w, http.StatusBadRequest, "DIGEST_INVALID", "bad name or digest")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		fail(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "blobs are read-only here")
		return
	}
	f, err := os.Open(s.blobPath(digest))
	if err != nil {
		fail(w, http.StatusNotFound, "BLOB_UNKNOWN", "blob unknown")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		fail(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}
	w.Header().Set("Docker-Content-Digest", digest)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("ETag", `"`+digest+`"`)
	http.ServeContent(w, r, "", st.ModTime(), f)
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) freeBytes() (uint64, bool) {
	if s.FreeBytes != nil {
		return s.FreeBytes(s.Dir)
	}
	free, _, ok := paths.DiskSpace(s.Dir)
	return free, ok
}

// short says whether the registry's disk has less than
// paths.KeepFreePercent free.
func (s *Server) short() bool {
	free, ok := s.freeBytes()
	_, size, sok := paths.DiskSpace(s.Dir)
	if s.SizeBytes != nil {
		size, sok = s.SizeBytes(s.Dir)
	}
	return ok && sok && size > 0 && free*100 < size*paths.KeepFreePercent
}

// minFree is the free space the registry leaves on its disk. A flat 50 GB
// refused every push on a coordinator with a small disk (a 20 GB server, a
// laptop with 40 GB free), and no machine could pull what another built: a
// tenth of the disk keeps the same margin on big disks.
func (s *Server) minFree() uint64 {
	if s.MinFreeBytes > 0 {
		return s.MinFreeBytes
	}
	const most = 50 << 30
	_, size, ok := paths.DiskSpace(s.Dir)
	if s.SizeBytes != nil {
		size, ok = s.SizeBytes(s.Dir)
	}
	if !ok || size == 0 || size/10 > most {
		return most
	}
	return size / 10
}

func (s *Server) startUpload(w http.ResponseWriter, r *http.Request, repo string) {
	if !nameRe.MatchString(repo) {
		fail(w, http.StatusBadRequest, "NAME_INVALID", "bad repository name")
		return
	}
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "start an upload with POST")
		return
	}
	// Blobs are shared by every repository, so a mount is a lookup.
	if mount := r.URL.Query().Get("mount"); digestRe.MatchString(mount) {
		if _, err := os.Stat(s.blobPath(mount)); err == nil {
			w.Header().Set("Location", "/v2/"+repo+"/blobs/"+mount)
			w.Header().Set("Docker-Content-Digest", mount)
			w.WriteHeader(http.StatusCreated)
			return
		}
	}
	_ = os.MkdirAll(filepath.Join(s.Dir, "uploads"), 0o755)
	if free, ok := s.freeBytes(); ok && free < s.minFree() {
		fail(w, http.StatusServiceUnavailable, "DENIED", fmt.Sprintf("the registry's disk has under %d GB free", s.minFree()>>30))
		return
	}
	id := newID()
	f, err := os.OpenFile(s.uploadPath(id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		fail(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}
	_ = f.Close()
	// A monolithic upload: POST ?digest= with the whole blob.
	if d := r.URL.Query().Get("digest"); d != "" {
		s.finishUpload(w, r, repo, id, d)
		return
	}
	s.uploadAccepted(w, repo, id, 0)
}

func (s *Server) uploadAccepted(w http.ResponseWriter, repo, id string, size int64) {
	w.Header().Set("Location", "/v2/"+repo+"/blobs/uploads/"+id)
	w.Header().Set("Docker-Upload-UUID", id)
	end := size - 1
	if end < 0 {
		end = 0
	}
	w.Header().Set("Range", fmt.Sprintf("0-%d", end))
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request, repo, id string) {
	if !nameRe.MatchString(repo) || !uuidRe.MatchString(id) {
		fail(w, http.StatusBadRequest, "BLOB_UPLOAD_INVALID", "bad upload")
		return
	}
	st, err := os.Stat(s.uploadPath(id))
	if err != nil {
		fail(w, http.StatusNotFound, "BLOB_UPLOAD_UNKNOWN", "upload unknown")
		return
	}
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Location", "/v2/"+repo+"/blobs/uploads/"+id)
		w.Header().Set("Docker-Upload-UUID", id)
		w.Header().Set("Range", fmt.Sprintf("0-%d", max(st.Size()-1, 0)))
		w.WriteHeader(http.StatusNoContent)
	case http.MethodPatch:
		if cr := r.Header.Get("Content-Range"); cr != "" {
			start, _, _ := strings.Cut(strings.TrimPrefix(cr, "bytes "), "-")
			if n, err := strconv.ParseInt(start, 10, 64); err == nil && n != st.Size() {
				w.Header().Set("Range", fmt.Sprintf("0-%d", max(st.Size()-1, 0)))
				fail(w, http.StatusRequestedRangeNotSatisfiable, "BLOB_UPLOAD_INVALID", "chunk out of order")
				return
			}
		}
		size, err := s.appendUpload(id, r.Body)
		if err != nil {
			fail(w, http.StatusInternalServerError, "BLOB_UPLOAD_INVALID", err.Error())
			return
		}
		s.uploadAccepted(w, repo, id, size)
	case http.MethodPut:
		s.finishUpload(w, r, repo, id, r.URL.Query().Get("digest"))
	case http.MethodDelete:
		_ = os.Remove(s.uploadPath(id))
		w.WriteHeader(http.StatusNoContent)
	default:
		fail(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "method not allowed")
	}
}

func (s *Server) appendUpload(id string, body io.Reader) (int64, error) {
	f, err := os.OpenFile(s.uploadPath(id), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	if _, err := io.Copy(f, body); err != nil {
		f.Close()
		return 0, err
	}
	st, err := f.Stat()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

func (s *Server) finishUpload(w http.ResponseWriter, r *http.Request, repo, id, digest string) {
	if !digestRe.MatchString(digest) {
		fail(w, http.StatusBadRequest, "DIGEST_INVALID", "a sha256 digest is required")
		return
	}
	if _, err := s.appendUpload(id, r.Body); err != nil {
		fail(w, http.StatusInternalServerError, "BLOB_UPLOAD_INVALID", err.Error())
		return
	}
	got, err := fileDigest(s.uploadPath(id))
	if err != nil || got != digest {
		_ = os.Remove(s.uploadPath(id))
		fail(w, http.StatusBadRequest, "DIGEST_INVALID", "the upload doesn't match its digest")
		return
	}
	dst := s.blobPath(digest)
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	if err := os.Rename(s.uploadPath(id), dst); err != nil {
		fail(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}
	w.Header().Set("Location", "/v2/"+repo+"/blobs/"+digest)
	w.Header().Set("Docker-Content-Digest", digest)
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusCreated)
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// manifestDoc is the part of an image manifest or index the registry reads.
type manifestDoc struct {
	MediaType string `json:"mediaType"`
	Config    struct {
		Digest string `json:"digest"`
	} `json:"config"`
	Layers []struct {
		Digest string `json:"digest"`
	} `json:"layers"`
	Manifests []struct {
		Digest   string `json:"digest"`
		Platform *struct {
			OS           string `json:"os"`
			Architecture string `json:"architecture"`
		} `json:"platform"`
	} `json:"manifests"`
}

func (s *Server) manifest(w http.ResponseWriter, r *http.Request, machine, repo, ref string) {
	if !nameRe.MatchString(repo) || (!digestRe.MatchString(ref) && !tagRe.MatchString(ref)) {
		fail(w, http.StatusBadRequest, "NAME_INVALID", "bad name or reference")
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		digest := ref
		if !digestRe.MatchString(ref) {
			d, err := os.ReadFile(s.tagPath(repo, ref))
			if err != nil {
				fail(w, http.StatusNotFound, "MANIFEST_UNKNOWN", "no tag "+ref+" in "+repo)
				return
			}
			digest = strings.TrimSpace(string(d))
			if s.OnUse != nil && !isCacheTag(ref) { // a pull resolves its tag with HEAD, then fetches by digest
				s.OnUse(machine, repo, ref, false)
			}
		}
		body, err := os.ReadFile(s.manifestPath(digest))
		if err != nil {
			fail(w, http.StatusNotFound, "MANIFEST_UNKNOWN", "manifest unknown")
			return
		}
		mt, _ := os.ReadFile(s.manifestPath(digest) + ".type")
		w.Header().Set("Content-Type", string(mt))
		w.Header().Set("Docker-Content-Digest", digest)
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	case http.MethodPut:
		s.putManifest(w, r, machine, repo, ref)
	default:
		fail(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "method not allowed")
	}
}

func (s *Server) putManifest(w http.ResponseWriter, r *http.Request, machine, repo, ref string) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		fail(w, http.StatusBadRequest, "MANIFEST_INVALID", err.Error())
		return
	}
	var doc manifestDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		fail(w, http.StatusBadRequest, "MANIFEST_INVALID", "not JSON")
		return
	}
	sum := sha256.Sum256(body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if digestRe.MatchString(ref) && ref != digest {
		fail(w, http.StatusBadRequest, "DIGEST_INVALID", "the manifest doesn't match its digest")
		return
	}
	// Everything it names must be here already.
	for _, d := range append(doc.blobs(), doc.children()...) {
		if !digestRe.MatchString(d) {
			fail(w, http.StatusBadRequest, "MANIFEST_INVALID", "bad digest "+d)
			return
		}
	}
	for _, d := range doc.blobs() {
		if _, err := os.Stat(s.blobPath(d)); err != nil {
			fail(w, http.StatusBadRequest, "MANIFEST_BLOB_UNKNOWN", "blob "+d+" isn't uploaded")
			return
		}
	}
	if arch := TagArch(ref); arch != "" {
		if err := s.checkArch(doc, arch); err != nil {
			fail(w, http.StatusBadRequest, "MANIFEST_INVALID", err.Error())
			return
		}
	}
	mt := r.Header.Get("Content-Type")
	if doc.MediaType != "" {
		mt = doc.MediaType
	}
	p := s.manifestPath(digest)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := writeAtomic(p, body); err != nil {
		fail(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}
	_ = writeAtomic(p+".type", []byte(mt))
	if !digestRe.MatchString(ref) {
		s.mu.Lock()
		tp := s.tagPath(repo, ref)
		_ = os.MkdirAll(filepath.Dir(tp), 0o755)
		err := writeAtomic(tp, []byte(digest))
		s.mu.Unlock()
		if err != nil {
			fail(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
			return
		}
		if s.OnUse != nil && !isCacheTag(ref) {
			s.OnUse(machine, repo, ref, true)
		}
		go s.GC()
	}
	w.Header().Set("Location", "/v2/"+repo+"/manifests/"+digest)
	w.Header().Set("Docker-Content-Digest", digest)
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusCreated)
}

func (d manifestDoc) blobs() []string {
	var out []string
	if d.Config.Digest != "" {
		out = append(out, d.Config.Digest)
	}
	for _, l := range d.Layers {
		out = append(out, l.Digest)
	}
	return out
}

func (d manifestDoc) children() []string {
	var out []string
	for _, m := range d.Manifests {
		out = append(out, m.Digest)
	}
	return out
}

// checkArch refuses a manifest that isn't for arch: an image's config must
// name it, and an index must list a manifest for it.
func (s *Server) checkArch(doc manifestDoc, arch string) error {
	if len(doc.Manifests) > 0 {
		for _, m := range doc.Manifests {
			if m.Platform != nil && m.Platform.Architecture == arch {
				return nil
			}
		}
		return fmt.Errorf("the index has no %s image", arch)
	}
	data, err := os.ReadFile(s.blobPath(doc.Config.Digest))
	if err != nil {
		return fmt.Errorf("no image config")
	}
	var cfg struct {
		Architecture string `json:"architecture"`
	}
	if json.Unmarshal(data, &cfg) != nil || cfg.Architecture != arch {
		return fmt.Errorf("the image is for %q, its tag says %s", cfg.Architecture, arch)
	}
	return nil
}

func (s *Server) tagsList(w http.ResponseWriter, r *http.Request, repo string) {
	if !nameRe.MatchString(repo) {
		fail(w, http.StatusBadRequest, "NAME_INVALID", "bad repository name")
		return
	}
	tags := []string{}
	for _, t := range s.tags(repo) {
		tags = append(tags, t.name)
	}
	sort.Strings(tags)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"name": repo, "tags": tags})
}

type tagInfo struct {
	name   string
	digest string
	at     time.Time
}

func (s *Server) tags(repo string) []tagInfo {
	dir := filepath.Join(s.Dir, "repos", filepath.FromSlash(repo), "_tags")
	entries, _ := os.ReadDir(dir)
	var out []tagInfo
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		d, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		out = append(out, tagInfo{name: e.Name(), digest: strings.TrimSpace(string(d)), at: info.ModTime()})
	}
	return out
}

// repos lists every repository that has tags.
func (s *Server) repos() []string {
	root := filepath.Join(s.Dir, "repos")
	var out []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == "_tags" {
			if rel, err := filepath.Rel(root, filepath.Dir(p)); err == nil {
				out = append(out, filepath.ToSlash(rel))
			}
			return filepath.SkipDir
		}
		return nil
	})
	return out
}

// GC keeps the newest KeepPerArch tags of each repository and architecture,
// every tag a queued or running job names (InUse), and every tag pushed in
// the last KeepRecent, and each cache tag whose image another kept tag
// names; then it removes manifests and blobs no kept tag reaches, and stale
// uploads. When its disk has less than
// paths.KeepFreePercent free, the same rule the workers keep, it keeps only
// the newest of each, besides those jobs' tags and the recent ones.
func (s *Server) GC() {
	s.gcMu.Lock()
	defer s.gcMu.Unlock()
	keep := s.KeepPerArch
	if keep <= 0 {
		keep = 3
	}
	if s.short() {
		keep = 1
	}
	recent := s.KeepRecent
	if recent <= 0 {
		recent = RecentGrace
	}
	var inUse map[string]map[string]bool
	dropTags := true
	if s.InUse != nil {
		var err error
		if inUse, err = s.InUse(); err != nil {
			dropTags = false // not knowing what jobs need, keep every tag
		}
	}
	s.mu.Lock()
	var live []string
	for _, repo := range s.repos() {
		byArch := map[string][]tagInfo{}
		var caches []tagInfo
		for _, t := range s.tags(repo) {
			if isCacheTag(t.name) {
				caches = append(caches, t)
				continue
			}
			byArch[TagArch(t.name)] = append(byArch[TagArch(t.name)], t)
		}
		kept := map[string]bool{}
		drop := func(t tagInfo) {
			_ = os.Remove(s.tagPath(repo, t.name))
			if s.OnRemove != nil {
				s.OnRemove(repo, t.name)
			}
		}
		for _, ts := range byArch {
			sort.Slice(ts, func(i, j int) bool { return ts[i].at.After(ts[j].at) })
			for i, t := range ts {
				if i < keep || !dropTags || inUse[repo][TagBuild(t.name)] || time.Since(t.at) < recent {
					live = append(live, t.digest)
					kept[t.digest] = true
					continue
				}
				drop(t)
			}
		}
		for _, t := range caches {
			if !dropTags || kept[t.digest] {
				live = append(live, t.digest)
				continue
			}
			drop(t)
		}
	}
	s.mu.Unlock()

	manifests, blobs := map[string]bool{}, map[string]bool{}
	var mark func(d string)
	mark = func(d string) {
		if manifests[d] || !digestRe.MatchString(d) {
			return
		}
		manifests[d] = true
		body, err := os.ReadFile(s.manifestPath(d))
		if err != nil {
			return
		}
		var doc manifestDoc
		if json.Unmarshal(body, &doc) != nil {
			return
		}
		for _, b := range doc.blobs() {
			blobs[b] = true
		}
		for _, c := range doc.children() {
			mark(c)
		}
	}
	for _, d := range live {
		mark(d)
	}
	sweep := func(dir string, keep map[string]bool, age time.Duration) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			name := strings.TrimSuffix(e.Name(), ".type")
			info, err := e.Info()
			if err != nil || time.Since(info.ModTime()) < age {
				continue
			}
			if keep == nil || !keep["sha256:"+name] {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	sweep(filepath.Join(s.Dir, "manifests", "sha256"), manifests, staleAfter)
	sweep(filepath.Join(s.Dir, "blobs", "sha256"), blobs, staleAfter)
	sweep(filepath.Join(s.Dir, "uploads"), nil, 24*time.Hour)
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ErrUnreachable is returned by clients when no coordinator address answers.
var ErrUnreachable = errors.New("the coordinator's registry didn't answer")
