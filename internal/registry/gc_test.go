package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// age makes a tag, and the manifest and blobs it names, older than every
// grace garbage collection gives.
func age(t *testing.T, s *Server, repo, tag string, m []byte) {
	t.Helper()
	past := time.Now().Add(-3 * time.Hour)
	_ = os.Chtimes(s.tagPath(repo, tag), past, past)
	_ = os.Chtimes(s.manifestPath(digestOf(m)), past, past)
	var doc manifestDoc
	_ = json.Unmarshal(m, &doc)
	for _, d := range doc.blobs() {
		_ = os.Chtimes(s.blobPath(d), past, past)
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// A tag a queued or running job will pull stays, however old and however
// many newer tags there are, even with the disk short; once the job is gone
// it is collected like any other.
func TestGCKeepsTheTagsOfJobsThatStillNeedThem(t *testing.T) {
	s, acc, _ := coordinator(t)
	s.KeepPerArch = 1
	s.SizeBytes = func(string) (uint64, bool) { return 100 << 30, true }
	s.FreeBytes = func(string) (uint64, bool) { return 10 << 30, true }
	gone := &uses{} // a push starts a collection of its own too
	s.OnRemove = func(repo, tag string) { gone.add(tag) }
	var mu sync.Mutex
	jobs := map[string]map[string]bool{"takt/app": {"aaaa": true}}
	s.InUse = func() (map[string]map[string]bool, error) {
		mu.Lock()
		defer mu.Unlock()
		return jobs, nil
	}
	base := openProxy(t, acc)
	repo := "takt/app"
	queued := image(t, base, repo, "amd64", "queued")
	putManifest(t, base, repo, "aaaa-amd64", queued)
	age(t, s, repo, "aaaa-amd64", queued)
	finished := image(t, base, repo, "amd64", "finished")
	putManifest(t, base, repo, "bbbb-amd64", finished)
	age(t, s, repo, "bbbb-amd64", finished)
	putManifest(t, base, repo, "cccc-amd64", image(t, base, repo, "amd64", "newest"))

	s.GC()
	if fmt.Sprint(gone.all()) != "[bbbb-amd64]" {
		t.Fatalf("removed %v, want only the finished job's tag", gone.all())
	}
	var doc manifestDoc
	_ = json.Unmarshal(queued, &doc)
	for _, p := range []string{s.tagPath(repo, "aaaa-amd64"), s.manifestPath(digestOf(queued)), s.blobPath(doc.Layers[0].Digest)} {
		if !exists(p) {
			t.Fatalf("%s of the queued job's image was removed", p)
		}
	}

	// The job finished: its tag is past the newest one and the grace.
	mu.Lock()
	jobs = map[string]map[string]bool{}
	mu.Unlock()
	s.GC()
	if fmt.Sprint(gone.all()) != "[bbbb-amd64 aaaa-amd64]" {
		t.Fatalf("removed %v, want the finished job's tag too", gone.all())
	}
	if exists(s.manifestPath(digestOf(queued))) || exists(s.blobPath(doc.Layers[0].Digest)) {
		t.Fatal("the collected tag's manifest or layer stayed")
	}
}

// Not knowing what the jobs need, garbage collection drops no tag.
func TestGCKeepsEveryTagWhenItCantListTheJobs(t *testing.T) {
	s, acc, _ := coordinator(t)
	s.KeepPerArch = 1
	gone := &uses{} // a push starts a collection of its own too
	s.OnRemove = func(repo, tag string) { gone.add(tag) }
	s.InUse = func() (map[string]map[string]bool, error) { return nil, errors.New("database is locked") }
	base := openProxy(t, acc)
	repo := "takt/app"
	old := image(t, base, repo, "amd64")
	putManifest(t, base, repo, "aaaa-amd64", old)
	age(t, s, repo, "aaaa-amd64", old)
	putManifest(t, base, repo, "bbbb-amd64", image(t, base, repo, "amd64", "v2"))
	s.GC()
	if len(gone.all()) != 0 || !exists(s.manifestPath(digestOf(old))) {
		t.Fatalf("removed %v without knowing the jobs", gone.all())
	}
}

// A tag pushed in the last KeepRecent stays even past the newest
// KeepPerArch: its push may be racing the submit of the job that needs it.
func TestGCKeepsTagsPushedRecently(t *testing.T) {
	s, acc, _ := coordinator(t)
	s.KeepPerArch = 1
	s.KeepRecent = time.Hour
	gone := &uses{} // a push starts a collection of its own too
	s.OnRemove = func(repo, tag string) { gone.add(tag) }
	base := openProxy(t, acc)
	repo := "takt/app"
	putManifest(t, base, repo, "aaaa-amd64", image(t, base, repo, "amd64"))
	past := time.Now().Add(-30 * time.Minute)
	_ = os.Chtimes(s.tagPath(repo, "aaaa-amd64"), past, past)
	putManifest(t, base, repo, "bbbb-amd64", image(t, base, repo, "amd64", "v2"))
	s.GC()
	if len(gone.all()) != 0 {
		t.Fatalf("removed %v pushed half an hour ago, within the hour's grace", gone.all())
	}
	s.KeepRecent = 10 * time.Minute
	s.GC()
	if fmt.Sprint(gone.all()) != "[aaaa-amd64]" {
		t.Fatalf("removed %v, want the tag past the grace", gone.all())
	}
}

// A layer shared by a kept and a dropped image stays; the dropped image's
// own layer goes.
func TestGCKeepsABlobAKeptImageShares(t *testing.T) {
	s, acc, _ := coordinator(t)
	s.KeepPerArch = 1
	base := openProxy(t, acc)
	repo := "takt/app"
	cfg := pushBlob(t, base, repo, []byte(`{"architecture":"amd64","os":"linux","rootfs":{"type":"layers"}}`))
	shared := pushBlob(t, base, repo, bytes.Repeat([]byte("base layer"), 1000))
	own := pushBlob(t, base, repo, bytes.Repeat([]byte("old app layer"), 1000))
	newer := pushBlob(t, base, repo, bytes.Repeat([]byte("new app layer"), 1000))
	manifest := func(layers ...string) []byte {
		ls := []map[string]any{}
		for _, l := range layers {
			ls = append(ls, map[string]any{"mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip", "digest": l})
		}
		m, _ := json.Marshal(map[string]any{
			"schemaVersion": 2,
			"mediaType":     "application/vnd.docker.distribution.manifest.v2+json",
			"config":        map[string]any{"mediaType": "application/vnd.docker.container.image.v1+json", "digest": cfg},
			"layers":        ls,
		})
		return m
	}
	old := manifest(shared, own)
	putManifest(t, base, repo, "aaaa-amd64", old)
	age(t, s, repo, "aaaa-amd64", old)
	putManifest(t, base, repo, "bbbb-amd64", manifest(shared, newer))
	s.GC()
	if exists(s.tagPath(repo, "aaaa-amd64")) || exists(s.manifestPath(digestOf(old))) || exists(s.blobPath(own)) {
		t.Fatal("the dropped image's tag, manifest or own layer stayed")
	}
	if !exists(s.blobPath(shared)) || !exists(s.blobPath(cfg)) {
		t.Fatal("a blob the kept image shares was removed")
	}
}

func TestTagBuildDropsTheArchitecture(t *testing.T) {
	for tag, want := range map[string]string{"0123abcd-amd64": "0123abcd", "0123abcd-arm64": "0123abcd", "f1": "f1"} {
		if got := TagBuild(tag); got != want {
			t.Errorf("TagBuild(%q) = %q, want %q", tag, got, want)
		}
	}
}

// A cache tag names the newest build of one Dockerfile a second time: it
// takes none of the newest tags' places, it isn't a build for warmth, and it
// goes once garbage collection drops the build it names.
func TestGCKeepsACacheTagWhileItsBuildIsKept(t *testing.T) {
	s, acc, used := coordinator(t)
	s.KeepPerArch = 2
	gone := &uses{}
	s.OnRemove = func(repo, tag string) { gone.add(tag) }
	base := openProxy(t, acc)
	repo := "takt/app"
	first := image(t, base, repo, "amd64", "first")
	putManifest(t, base, repo, "aaaa-amd64", first)
	putManifest(t, base, repo, CacheTag("k", "amd64"), first)
	age(t, s, repo, "aaaa-amd64", first)
	age(t, s, repo, CacheTag("k", "amd64"), first)
	second := image(t, base, repo, "amd64", "second")
	putManifest(t, base, repo, "bbbb-amd64", second)
	age(t, s, repo, "bbbb-amd64", second)

	s.GC()
	if len(gone.all()) != 0 {
		t.Fatalf("removed %v: the cache tag took a build's place", gone.all())
	}
	for _, u := range used.all() {
		if strings.Contains(u, "cache-") {
			t.Fatalf("a cache tag counted as a build: %q", u)
		}
	}

	putManifest(t, base, repo, "cccc-amd64", image(t, base, repo, "amd64", "third"))
	s.GC()
	if fmt.Sprint(gone.all()) != "[aaaa-amd64 cache-k-amd64]" {
		t.Fatalf("removed %v, want the oldest build and its cache tag", gone.all())
	}
	if exists(s.manifestPath(digestOf(first))) {
		t.Fatal("the dropped build's manifest is still here")
	}
}
