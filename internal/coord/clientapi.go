package coord

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"takt.now/takt/internal/gitship"
	"takt.now/takt/internal/model"
)

// The client API (submit, status, wait, logs, cancel, machines, sleep and
// wake) is served twice: on the coordinator's Unix socket for its own
// machine, and under ClientPath on the port workers dial in on, for the CLI
// and MCP on every other joined machine. There a request carries that
// machine's worker token, so nothing new is handed out: the identity the
// join line wrote for the worker is the identity of its CLI too.

// pendingTokenWait is how long a request with a join token no worker has
// connected with yet waits for the worker (remoteClientAPI).
var pendingTokenWait = 10 * time.Second

type clientMachineKey struct{}

// clientMachine is the joined machine a request came from over HTTPS, or ""
// for the coordinator's own socket.
func clientMachine(r *http.Request) string {
	name, _ := r.Context().Value(clientMachineKey{}).(string)
	return name
}

// remoteClientAPI serves the client API to joined machines: a token that
// names a joined, unrevoked machine, or 401.
func (c *Coordinator) remoteClientAPI() http.Handler {
	mux := http.NewServeMux()
	c.addRoutes(mux, true)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Takt-Version", model.BuildVersion)
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		name := ""
		if ok && tok != "" {
			name = c.tokens.machineFor(tok)
			// Right after a join the machine's CLI can ask before its
			// worker has connected and bound the token to its name: it
			// waits for that a little, then says what is going on.
			for deadline := time.Now().Add(pendingTokenWait); name == "" && c.tokens.pending(tok); {
				if time.Now().After(deadline) {
					http.Error(w, "this machine joined the fleet, and its worker hasn't connected to the coordinator yet: try again in a few seconds (if it stays this way, the worker's log on this machine says why)", http.StatusServiceUnavailable)
					return
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(200 * time.Millisecond):
				}
				name = c.tokens.machineFor(tok)
			}
		}
		if name == "" {
			http.Error(w, "unknown or revoked token: this machine isn't part of a Takt fleet; run the join command from the coordinator (takt join-command)", http.StatusUnauthorized)
			return
		}
		// A job VM's token is its worker's, for one job: the worker links up
		// and reports events for the log, and that is all. The code the job
		// runs in the VM can read the token, so it must not be a way to
		// submit or cancel jobs, read other jobs' logs, or sleep machines.
		if c.tokens.oneJob(tok) && !(r.Method == http.MethodPost && r.URL.Path == "/worker/event") {
			http.Error(w, "this token belongs to one job's VM, which can't use Takt's client API", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientMachineKey{}, name)))
	})
}

// MaxBundleBytes bounds one snapshot upload.
const MaxBundleBytes = 4 << 30

func (c *Coordinator) bareRepo(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !gitship.ValidRepoID.MatchString(id) {
		http.Error(w, "bad repository id", http.StatusBadRequest)
		return "", false
	}
	return filepath.Join(c.stateDir, "repos", id+".git"), true
}

// repoHaves lists the newest snapshots the coordinator holds of a
// repository, so a remote submitter bundles only what is new.
func (c *Coordinator) repoHaves(w http.ResponseWriter, r *http.Request) {
	bare, ok := c.bareRepo(w, r)
	if !ok {
		return
	}
	haves := gitship.Haves(bare, 64)
	if haves == nil {
		haves = []string{}
	}
	writeJSON(w, haves, nil)
}

// repoBundle takes a remote submitter's snapshot bundle into the bare
// repository workers are shipped from. Any joined machine may send one,
// trusted or not (its own jobs need it), so it only ever adds snapshots:
// one that is there already belongs to a job, maybe another machine's.
func (c *Coordinator) repoBundle(w http.ResponseWriter, r *http.Request) {
	bare, ok := c.bareRepo(w, r)
	if !ok {
		return
	}
	if err := os.MkdirAll(filepath.Join(c.stateDir, "repos"), 0o755); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	f, err := os.CreateTemp(filepath.Join(c.stateDir, "repos"), "upload-*.bundle")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer os.Remove(f.Name())
	up := c.uploading(r)
	defer c.uploaded(up)
	_, err = io.Copy(f, countingReader{http.MaxBytesReader(w, r.Body, MaxBundleBytes), &up.bytes})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		http.Error(w, "upload: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := gitship.TakeBundle(bare, f.Name()); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"status": "ok"}, nil)
}

// upload is a bundle on its way in for a job that is not submitted yet.
type upload struct {
	model.Upload
	bytes atomic.Int64
}

type countingReader struct {
	io.Reader
	n *atomic.Int64
}

func (r countingReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.n.Add(int64(n))
	return n, err
}

// uploading notes a bundle request that says which job it is for, for as
// long as the request lasts: nothing to expire when a submitter vanishes.
// An older submitter names no job, and its upload stays out of the queue.
func (c *Coordinator) uploading(r *http.Request) *upload {
	q := r.URL.Query()
	up := &upload{}
	if q.Get("name") == "" {
		return up
	}
	clip := func(v string) string {
		if len(v) > 200 {
			v = v[:200]
		}
		return v
	}
	prio, _ := strconv.Atoi(q.Get("priority"))
	total, _ := strconv.ParseInt(q.Get("estimate"), 10, 64)
	submitter, _ := r.Context().Value(clientMachineKey{}).(string)
	up.Upload = model.Upload{
		Name: clip(q.Get("name")), Project: clip(q.Get("project")), RequestedBy: clip(q.Get("by")), Submitter: submitter,
		Priority:  model.Priority(min(max(prio, int(model.PriorityIdle)), int(model.PriorityShip))),
		StartedAt: time.Now(), TotalBytes: max(0, total),
	}
	c.uploadsMu.Lock()
	if c.uploads == nil {
		c.uploads = map[*upload]bool{}
	}
	c.uploads[up] = true
	c.uploadsMu.Unlock()
	return up
}

func (c *Coordinator) uploaded(up *upload) {
	c.uploadsMu.Lock()
	delete(c.uploads, up)
	c.uploadsMu.Unlock()
}

// Uploads lists the snapshots arriving now, oldest first.
func (c *Coordinator) Uploads() []model.Upload {
	c.uploadsMu.Lock()
	defer c.uploadsMu.Unlock()
	var out []model.Upload
	for up := range c.uploads {
		u := up.Upload
		u.Bytes = up.bytes.Load()
		u.WaitShort, u.WaitReason = u.Progress(), model.UploadReason(u)
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b model.Upload) int { return a.StartedAt.Compare(b.StartedAt) })
	return out
}

// repoSetRef names a commit the coordinator already has (a base branch it
// got with an earlier snapshot). Like repoBundle, it never moves a name.
func (c *Coordinator) repoSetRef(w http.ResponseWriter, r *http.Request) {
	bare, ok := c.bareRepo(w, r)
	if !ok {
		return
	}
	var in struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := gitship.AddRefs(bare, []gitship.Ref{{Name: in.Ref, SHA: in.SHA}}); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"status": "ok"}, nil)
}
