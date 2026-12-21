//go:build !windows

package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"takt.now/takt/internal/registry"
)

// fakeImages is a Docker daemon of one platform with a registry behind it.
type fakeImages struct {
	mu        sync.Mutex
	platform  string
	local     map[string]string // ref -> platform
	remote    map[string]string // registry ref (no host) -> platform
	pushErr   error
	calls     []string
	pushLog   []string
	builtFrom []string // each build's cacheFrom
}

func newFakeImages(platform string) *fakeImages {
	return &fakeImages{platform: platform, local: map[string]string{}, remote: map[string]string{}}
}

func (f *fakeImages) log(s string) {
	f.calls = append(f.calls, s)
}

func stripHost(ref string) string {
	_, rest, _ := strings.Cut(ref, "/")
	return rest
}

func (f *fakeImages) Has(_ context.Context, ref string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.local[ref]
	return ok
}
func (f *fakeImages) Platform(context.Context) string { return f.platform }
func (f *fakeImages) ImagePlatform(_ context.Context, ref string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.local[ref]
}
func (f *fakeImages) Pull(_ context.Context, ref, platform string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log("pull " + stripHost(ref) + " " + platform)
	p, ok := f.remote[stripHost(ref)]
	if !ok {
		return errors.New("docker pull: exit status 1: manifest unknown")
	}
	f.local[ref] = p
	return nil
}
func (f *fakeImages) Tag(_ context.Context, src, dst string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.local[src]
	if !ok {
		return fmt.Errorf("no image %s", src)
	}
	f.local[dst] = p
	return nil
}
func (f *fakeImages) Untag(_ context.Context, ref string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.local, ref)
}
func (f *fakeImages) Push(_ context.Context, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log("push " + stripHost(ref))
	if f.pushErr != nil {
		return f.pushErr
	}
	f.remote[stripHost(ref)] = f.local[ref]
	return nil
}

// fakeDaemon is the daemon the fake background push uses.
var fakeDaemon *fakeImages

func withRegistry(t *testing.T, err error) *int {
	t.Helper()
	opened := 0
	oldPush := startPush
	startPush = func(p pushRequest) error {
		if err := pushBuilt(context.Background(), fakeDaemon, p); err != nil {
			fakeDaemon.pushLog = append(fakeDaemon.pushLog, "couldn't push "+p.Tag)
		}
		return nil
	}
	t.Cleanup(func() { startPush = oldPush })
	old := openRegistry
	openRegistry = func(context.Context, registry.Access) (string, func(), error) {
		if err != nil {
			return "", nil, err
		}
		opened++
		return "127.0.0.1:5999", func() {}, nil
	}
	t.Cleanup(func() { openRegistry = old })
	return &opened
}

var acc = &registry.Access{URLs: []string{"https://workstation.local:7743"}, Pin: "sha256//x", Token: "t"}

const tag = "takt/chatwithwork:0123456789abcdef"

func builder(d *fakeImages, builds *int) func(string) error {
	fakeDaemon = d
	return func(cacheFrom string) error {
		*builds++
		d.builtFrom = append(d.builtFrom, cacheFrom)
		d.local[tag] = d.platform
		return nil
	}
}

func TestABuildIsPushedAndAnotherMachinePullsIt(t *testing.T) {
	withRegistry(t, nil)
	workstation := newFakeImages("linux/amd64")
	builds := 0
	var log bytes.Buffer
	err := builtImage(context.Background(), workstation, acc, tag, "takt/chatwithwork", "k", builder(workstation, &builds), &log)
	if err != nil {
		t.Fatal(err)
	}
	if builds != 1 || !strings.Contains(log.String(), "pushing "+tag+" (amd64)") || len(workstation.remote) != 2 {
		t.Fatalf("builds=%d log:\n%s", builds, log.String())
	}
	if _, ok := workstation.local["127.0.0.1:5999/takt/chatwithwork:0123456789abcdef-amd64"]; ok {
		t.Fatal("the registry's name for the image was left behind")
	}

	// gpubox shares workstation's registry and pulls instead of building.
	gpubox := newFakeImages("linux/amd64")
	gpubox.remote = workstation.remote
	builds = 0
	log.Reset()
	err = builtImage(context.Background(), gpubox, acc, tag, "takt/chatwithwork", "k", builder(gpubox, &builds), &log)
	if err != nil {
		t.Fatal(err)
	}
	if builds != 0 || gpubox.local[tag] != "linux/amd64" {
		t.Fatalf("gpubox built (%d) or lacks the image: %v\n%s", builds, gpubox.local, log.String())
	}
	if len(gpubox.local) != 1 {
		t.Fatalf("gpubox kept the registry's name: %v", gpubox.local)
	}
	if !strings.Contains(log.String(), "pulled "+tag) {
		t.Fatalf("log:\n%s", log.String())
	}
}

func TestAnArm64MachineNeverPullsTheAmd64Build(t *testing.T) {
	withRegistry(t, nil)
	workstation := newFakeImages("linux/amd64")
	builds := 0
	_ = builtImage(context.Background(), workstation, acc, tag, "takt/chatwithwork", "k", builder(workstation, &builds), &bytes.Buffer{})

	mac := newFakeImages("linux/arm64") // the Mac's Linux VM
	mac.remote = workstation.remote
	builds = 0
	var log bytes.Buffer
	err := builtImage(context.Background(), mac, acc, tag, "takt/chatwithwork", "k", builder(mac, &builds), &log)
	if err != nil {
		t.Fatal(err)
	}
	if builds != 1 || mac.local[tag] != "linux/arm64" {
		t.Fatalf("the Mac should build its own arm64 image: builds=%d %v", builds, mac.local)
	}
	want := []string{"pull takt/chatwithwork:0123456789abcdef-arm64 linux/arm64", "push takt/chatwithwork:0123456789abcdef-arm64", "push takt/chatwithwork:cache-k-arm64"}
	if fmt.Sprint(mac.calls) != fmt.Sprint(want) {
		t.Fatalf("calls %q, want %q", mac.calls, want)
	}
	if len(workstation.remote) != 4 {
		t.Fatalf("the registry should hold one image and one cache name per arch: %v", workstation.remote)
	}
}

func TestAPulledImageOfTheWrongPlatformIsDropped(t *testing.T) {
	withRegistry(t, nil)
	gpubox := newFakeImages("linux/amd64")
	// Mislabelled in the registry: an arm64 image under the amd64 tag.
	gpubox.remote["takt/chatwithwork:0123456789abcdef-amd64"] = "linux/arm64"
	builds := 0
	var log bytes.Buffer
	err := builtImage(context.Background(), gpubox, acc, tag, "takt/chatwithwork", "k", builder(gpubox, &builds), &log)
	if err != nil {
		t.Fatal(err)
	}
	if builds != 1 || gpubox.local[tag] != "linux/amd64" {
		t.Fatalf("builds=%d local=%v", builds, gpubox.local)
	}
	for ref := range gpubox.local {
		if strings.HasPrefix(ref, "127.0.0.1") {
			t.Fatalf("the wrong-platform pull was kept as %s", ref)
		}
	}
}

func TestAnUnreachableRegistryBuildsLocallyAsBefore(t *testing.T) {
	withRegistry(t, fmt.Errorf("%w: dial tcp: connection refused", registry.ErrUnreachable))
	laptop := newFakeImages("linux/amd64")
	builds := 0
	var log bytes.Buffer
	err := builtImage(context.Background(), laptop, acc, tag, "takt/chatwithwork", "k", builder(laptop, &builds), &log)
	if err != nil {
		t.Fatal(err)
	}
	if builds != 1 || len(laptop.calls) != 0 {
		t.Fatalf("builds=%d calls=%v", builds, laptop.calls)
	}
	if !strings.Contains(log.String(), "didn't answer from this machine") {
		t.Fatalf("log:\n%s", log.String())
	}
}

func TestAFailedPushKeepsTheLocalBuild(t *testing.T) {
	withRegistry(t, nil)
	gpubox := newFakeImages("linux/amd64")
	gpubox.pushErr = errors.New("docker push: exit status 1: DENIED: the registry's disk has under 50 GB free")
	builds := 0
	var log bytes.Buffer
	err := builtImage(context.Background(), gpubox, acc, tag, "takt/chatwithwork", "k", builder(gpubox, &builds), &log)
	if err != nil {
		t.Fatal(err)
	}
	if gpubox.local[tag] == "" || len(gpubox.pushLog) != 1 {
		t.Fatalf("local=%v pushes=%v log:\n%s", gpubox.local, gpubox.pushLog, log.String())
	}
}

func TestNoRegistryAndImagesAlreadyHereSkipIt(t *testing.T) {
	opened := withRegistry(t, nil)
	gpubox := newFakeImages("linux/amd64")
	builds := 0
	_ = builtImage(context.Background(), gpubox, nil, tag, "takt/chatwithwork", "k", builder(gpubox, &builds), &bytes.Buffer{})
	if builds != 1 || *opened != 0 || len(gpubox.calls) != 0 {
		t.Fatalf("without access: builds=%d opened=%d calls=%v", builds, *opened, gpubox.calls)
	}
	_ = builtImage(context.Background(), gpubox, acc, tag, "takt/chatwithwork", "k", builder(gpubox, &builds), &bytes.Buffer{})
	if builds != 1 || *opened != 0 {
		t.Fatalf("an image already here was built (%d) or the registry opened (%d)", builds, *opened)
	}
	// A daemon whose platform the registry doesn't keep builds without it.
	odd := newFakeImages("linux/riscv64")
	_ = builtImage(context.Background(), odd, acc, tag, "takt/chatwithwork", "k", builder(odd, &builds), &bytes.Buffer{})
	if *opened != 0 {
		t.Fatal("opened the registry for an architecture it doesn't keep")
	}
}

func TestRegistryAccessComesFromTheJobFirst(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if got := registryFor(ExecRequest{}); got != nil {
		t.Fatalf("no link config and nothing in the job: %+v", got)
	}
	if got := registryFor(ExecRequest{Registry: acc}); got != acc {
		t.Fatalf("job access not used: %+v", got)
	}
	t.Setenv("TAKT_REGISTRY", "off")
	if got := registryFor(ExecRequest{Registry: acc}); got != nil {
		t.Fatal("TAKT_REGISTRY=off still used the registry")
	}
}

func TestTheJobDoesNotWaitForThePush(t *testing.T) {
	withRegistry(t, nil)
	var started []pushRequest
	startPush = func(p pushRequest) error { started = append(started, p); return nil }
	gpubox := newFakeImages("linux/amd64")
	builds := 0
	var log bytes.Buffer
	if err := builtImage(context.Background(), gpubox, acc, tag, "takt/chatwithwork", "k", builder(gpubox, &builds), &log); err != nil {
		t.Fatal(err)
	}
	// builtImage returned with the push only started: nothing pushed yet.
	if len(started) != 1 || len(gpubox.remote) != 0 {
		t.Fatalf("started=%v remote=%v", started, gpubox.remote)
	}
	want := pushRequest{Tag: tag, Remote: "takt/chatwithwork:0123456789abcdef-amd64", Cache: "takt/chatwithwork:cache-k-amd64", Access: *acc}
	if fmt.Sprint(started[0]) != fmt.Sprint(want) {
		t.Fatalf("push request %+v, want %+v", started[0], want)
	}
	if !strings.Contains(log.String(), "in the background") {
		t.Fatalf("log:\n%s", log.String())
	}
	// The background process pushes it, through a proxy of its own.
	fakeDaemon = gpubox
	if err := pushBuilt(context.Background(), gpubox, started[0]); err != nil {
		t.Fatal(err)
	}
	if gpubox.remote["takt/chatwithwork:0123456789abcdef-amd64"] != "linux/amd64" || gpubox.remote["takt/chatwithwork:cache-k-amd64"] != "linux/amd64" || len(gpubox.local) != 1 {
		t.Fatalf("remote=%v local=%v", gpubox.remote, gpubox.local)
	}
}

func TestAStartPushFailureKeepsTheBuild(t *testing.T) {
	withRegistry(t, nil)
	startPush = func(pushRequest) error { return fmt.Errorf("no systemd-run") }
	gpubox := newFakeImages("linux/amd64")
	builds := 0
	var log bytes.Buffer
	if err := builtImage(context.Background(), gpubox, acc, tag, "takt/chatwithwork", "k", builder(gpubox, &builds), &log); err != nil {
		t.Fatal(err)
	}
	if gpubox.local[tag] == "" || !strings.Contains(log.String(), "couldn't start pushing") {
		t.Fatalf("local=%v log:\n%s", gpubox.local, log.String())
	}
}

// A build takes the last build's layers through the proxy, so the proxy
// stays open until the build is done; without a registry it builds as
// before, from nothing but this machine's cache.
func TestABuildTakesTheLastBuildsLayersThroughTheOpenProxy(t *testing.T) {
	withRegistry(t, nil)
	open := false
	openRegistry = func(context.Context, registry.Access) (string, func(), error) {
		open = true
		return "127.0.0.1:5999", func() { open = false }, nil
	}
	gpubox := newFakeImages("linux/amd64")
	var openDuringBuild bool
	build := func(cacheFrom string) error {
		openDuringBuild = open
		gpubox.builtFrom = append(gpubox.builtFrom, cacheFrom)
		gpubox.local[tag] = gpubox.platform
		return nil
	}
	fakeDaemon = gpubox
	if err := builtImage(context.Background(), gpubox, acc, tag, "takt/chatwithwork", "k", build, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if want := "127.0.0.1:5999/takt/chatwithwork:cache-k-amd64"; fmt.Sprint(gpubox.builtFrom) != "["+want+"]" || !openDuringBuild || open {
		t.Fatalf("cacheFrom=%q open during build=%v open after=%v", gpubox.builtFrom, openDuringBuild, open)
	}

	withRegistry(t, fmt.Errorf("%w: connection refused", registry.ErrUnreachable))
	laptop := newFakeImages("linux/amd64")
	builds := 0
	_ = builtImage(context.Background(), laptop, acc, tag, "takt/chatwithwork", "k", builder(laptop, &builds), &bytes.Buffer{})
	noKey := newFakeImages("linux/amd64")
	withRegistry(t, nil)
	_ = builtImage(context.Background(), noKey, acc, tag, "takt/chatwithwork", "", builder(noKey, &builds), &bytes.Buffer{})
	if fmt.Sprint(laptop.builtFrom, noKey.builtFrom) != "[] []" {
		t.Fatalf("unreachable registry or no cache key still gave a cache: %q %q", laptop.builtFrom, noKey.builtFrom)
	}
}

// BuildKit fetches a cached layer only when a step needs it: a registry
// gone by then fails the build, which then goes again without the cache.
// A step's own failure isn't the registry's.
func TestCacheLostReadsTheBuildsLastLines(t *testing.T) {
	ref := "127.0.0.1:41234/takt/app:cache-k-amd64"
	lost := `#6 importing cache manifest from 127.0.0.1:41234/takt/app:cache-k-amd64
#6 DONE 0.1s
#9 ERROR: failed to copy: httpReadSeeker: failed open: failed to do request: Get "https://127.0.0.1:41234/v2/takt/app/blobs/sha256:b4": dial tcp 127.0.0.1:41234: connect: connection refused
------
ERROR: failed to build: failed to solve: failed to compute cache key: failed to copy: Get "https://127.0.0.1:41234/v2/takt/app/blobs/sha256:b4": connection refused
`
	failed := `#6 importing cache manifest from 127.0.0.1:41234/takt/app:cache-k-amd64
#6 DONE 0.1s
#9 [3/3] RUN bundle install
#9 ERROR: process "/bin/sh -c bundle install" did not complete successfully: exit code: 1
------
ERROR: failed to build: failed to solve: process "/bin/sh -c bundle install" did not complete successfully: exit code: 1
`
	if !cacheLost([]byte(lost), ref) || cacheLost([]byte(failed), ref) {
		t.Fatal("cacheLost must blame the registry only when the build's end names it")
	}
}
