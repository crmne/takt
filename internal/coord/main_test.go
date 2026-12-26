package coord

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"takt.now/takt/internal/paths"
)

// A coordinator whose state is the default one keeps its registry in Takt's
// cache directory: tests that set TAKT_STATE_DIR would otherwise write into
// the real one of the machine running them.
func TestMain(m *testing.M) {
	if os.Getenv("TAKT_TEST_PREVIEW") != "" {
		os.Exit(m.Run()) // a preview's server (TestPreviewServer), run outside the checkout: it can build nothing
	}
	dir, err := os.MkdirTemp("", "takt-coord-cache-")
	if err != nil {
		panic(err)
	}
	os.Setenv("TAKT_CACHE_DIR", dir)
	paths.IgnoreSystemInstall() // never the machine's real system install (/etc/takt/system.json)
	// No background git gc in tests: a detached auto-gc kept writing into a
	// test's temp repo while t.TempDir removed it ("directory not empty"),
	// failing TestSnapshotsShipFromAnotherMachineAsBundles now and then.
	os.Setenv("GIT_CONFIG_COUNT", "2")
	os.Setenv("GIT_CONFIG_KEY_0", "gc.auto")
	os.Setenv("GIT_CONFIG_VALUE_0", "0")
	os.Setenv("GIT_CONFIG_KEY_1", "gc.autoDetach")
	os.Setenv("GIT_CONFIG_VALUE_1", "false")
	// The coordinator's own machine is this one, in this process: never
	// let a test's settings start a real Windows image build or pull here.
	os.Setenv("TAKT_WINDOWS_VMS", "off")
	// Jobs run as they do on a worker: a takt binary runs each one apart.
	// A machine without Go gets one built elsewhere, in TAKT_WORKER_BIN.
	if os.Getenv("TAKT_WORKER_BIN") == "" {
		bin := filepath.Join(dir, "takt"+exeSuffix())
		if out, err := exec.Command("go", "build", "-o", bin, "takt.now/takt/cmd/takt").CombinedOutput(); err != nil {
			panic("building takt for the tests' jobs: " + err.Error() + "\n" + string(out))
		}
		os.Setenv("TAKT_WORKER_BIN", bin)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// The registry is rebuildable, so it lives with the cache (TAKT_CACHE_DIR
// moves it); a coordinator given a state directory of its own keeps it there.
func TestRegistryDirFollowsTheCacheDir(t *testing.T) {
	state := t.TempDir()
	t.Setenv("TAKT_STATE_DIR", state)
	t.Setenv("TAKT_CACHE_DIR", "/big/takt")
	if got := registryDir(state); got != filepath.Join("/big/takt", "registry") {
		t.Fatalf("default state: registry in %q", got)
	}
	other := t.TempDir()
	if got := registryDir(other); got != filepath.Join(other, "registry") {
		t.Fatalf("own state: registry in %q", got)
	}
}
