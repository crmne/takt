package desktop

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// A newer Takt's mod can have files the installed one lacks, such as icons.
func TestUpgradeAddsFilesToAnInstalledMod(t *testing.T) {
	path := filepath.Join(t.TempDir(), "takt")
	old := fstest.MapFS{"main.js": {Data: []byte("old")}, "mod.json": {Data: []byte("{}")}}
	next := fstest.MapFS{"icon-add.svg": {Data: []byte("<svg/>")}, "main.js": {Data: []byte("new")}, "mod.json": {Data: []byte("{}")}}
	for _, bundle := range []fstest.MapFS{old, next} {
		if err := SyncBundle(path, bundle, true, nil); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(path, "main.js")); string(b) != "new" {
		t.Fatalf("main.js is %q", b)
	}
	if _, err := os.Stat(filepath.Join(path, "icon-add.svg")); err != nil {
		t.Fatal(err)
	}
	// An edited file still stops a later install, and removal takes the
	// added files too.
	if err := os.WriteFile(filepath.Join(path, "main.js"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if SyncBundle(path, old, true, nil) == nil {
		t.Fatal("replaced an edited mod")
	}
	if err := os.WriteFile(filepath.Join(path, "main.js"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SyncBundle(path, next, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left the mod behind")
	}
}

func TestLocalDesktopLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERDR_APP_HOME", "")
	base := appHome(home)
	ensure := func() {
		t.Helper()
		if err := Ensure(home); err != nil {
			t.Fatal(err)
		}
	}
	ensure()
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Fatal("created a Herdr profile")
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	ensure()
	path := filepath.Join(base, "mods", "takt", "main.js")
	first, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	ensure()
	if next, err := os.Stat(path); err != nil || !os.SameFile(first, next) {
		t.Fatal("rewrote unchanged mod")
	}
	if _, err := Configure(home, false); err != nil {
		t.Fatal(err)
	}
	ensure()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("ignored explicit uninstall")
	}
	if _, err := Configure(home, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "layouts")); !os.IsNotExist(err) {
		t.Fatal("changed layouts")
	}
}

// Paseo's plugin keeps its modules in folders. Removal takes the folders
// the installer made and leaves a user's own files where they are.
func TestNestedBundle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "takt")
	bundle := fstest.MapFS{"index.ts": {Data: []byte("entry")}, "client/view.tsx": {Data: []byte("view")}, "shared/deep/rpc.ts": {Data: []byte("rpc")}}
	if err := SyncBundle(path, bundle, true, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(path, "shared", "deep", "rpc.ts")); string(b) != "rpc" {
		t.Fatalf("rpc.ts is %q", b)
	}
	if err := os.WriteFile(filepath.Join(path, "client", "view.tsx"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if SyncBundle(path, bundle, false, nil) == nil {
		t.Fatal("removed an edited file")
	}
	if err := os.WriteFile(filepath.Join(path, "client", "view.tsx"), []byte("view"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "client", "notes"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SyncBundle(path, bundle, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "shared")); !os.IsNotExist(err) {
		t.Fatal("left an empty folder")
	}
	if b, _ := os.ReadFile(filepath.Join(path, "client", "notes")); string(b) != "mine" {
		t.Fatal("removed a user's file")
	}
}

// Receipts from earlier releases hash a flat mod's files in fs.ReadDir
// order, so an upgrade must find the same digest.
func TestFlatBundleKeepsEarlierReceipts(t *testing.T) {
	mod, err := fs.Sub(Files, "mods/takt")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(mod, ".")
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	for _, e := range entries {
		b, err := fs.ReadFile(mod, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(h, "%s %x\n", e.Name(), sha256.Sum256(b))
	}
	names, err := bundleFiles(mod)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := digestFiles(mod, names)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("%x\n", h.Sum(nil)); string(digest) != want {
		t.Fatalf("digest %s, earlier releases wrote %s", digest, want)
	}
}

func TestNestedBundleRefusesLinkedFolders(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	root := t.TempDir()
	path, elsewhere := filepath.Join(root, "takt"), filepath.Join(root, "elsewhere")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(elsewhere, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(path, "client")); err != nil {
		t.Fatal(err)
	}
	bundle := fstest.MapFS{"client/view.tsx": {Data: []byte("view")}}
	if SyncBundle(path, bundle, true, nil) == nil {
		t.Fatal("wrote through a linked folder")
	}
	if rest, _ := os.ReadDir(elsewhere); len(rest) != 0 {
		t.Fatal("wrote outside the plugin folder")
	}
}

// flaky reads each file once, then fails: the checksums succeed and the
// copy stops after its first file, a.ts.
type flaky struct {
	fstest.MapFS
	read map[string]bool
}

func (f flaky) ReadFile(name string) ([]byte, error) {
	if f.read[name] && name != "a.ts" {
		return nil, fs.ErrPermission
	}
	f.read[name] = true
	return f.MapFS.ReadFile(name)
}

func TestFailedFirstCopyLeavesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "takt")
	bundle := fstest.MapFS{"a.ts": {Data: []byte("a")}, "client/b.tsx": {Data: []byte("b")}}
	if SyncBundle(path, flaky{bundle, map[string]bool{}}, true, nil) == nil {
		t.Fatal("copy should fail")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left a partial copy")
	}
	if err := SyncBundle(path, bundle, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := SyncBundle(path, bundle, false, nil); err != nil {
		t.Fatal(err)
	}
}

// earlierInstall lays out files as an earlier release left them, with its
// one-digest receipt.
func earlierInstall(t *testing.T, path string, files fstest.MapFS) {
	t.Helper()
	var names []string
	for name, f := range files {
		names = append(names, name)
		full := filepath.Join(path, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, f.Data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(names)
	digest, err := digestFiles(files, names)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, receipt), digest, 0600); err != nil {
		t.Fatal(err)
	}
}

// A receipt from an earlier release holds one digest. It still proves the
// files are Takt's, and the upgrade writes the per-file receipt.
func TestEarlierReceiptUpgrades(t *testing.T) {
	path := filepath.Join(t.TempDir(), "takt")
	earlierInstall(t, path, fstest.MapFS{"main.js": {Data: []byte("old")}, "mod.json": {Data: []byte("{}")}})
	next := fstest.MapFS{"main.js": {Data: []byte("new")}, "mod.json": {Data: []byte("{}")}}
	if err := SyncBundle(path, next, true, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(path, "main.js")); string(b) != "new" {
		t.Fatalf("main.js is %q", b)
	}
	b, _ := os.ReadFile(filepath.Join(path, receipt))
	src := []string{"main.js", "mod.json"}
	want, _ := sums(next, src)
	if string(b) != string(receiptFor(src, want)) {
		t.Fatalf("receipt %q", b)
	}
}

// A file an earlier version installed and this one dropped no longer blocks
// an upgrade or removal, unless someone edited it.
func TestDroppedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "takt")
	old := fstest.MapFS{"index.ts": {Data: []byte("a")}, "client/settings.tsx": {Data: []byte("s")}}
	next := fstest.MapFS{"index.ts": {Data: []byte("b")}}
	if err := SyncBundle(path, old, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := SyncBundle(path, next, true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "client")); !os.IsNotExist(err) {
		t.Fatal("kept the dropped file")
	}

	if err := SyncBundle(path, old, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := SyncBundle(path, next, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("removal left a file the receipt lists")
	}

	if err := SyncBundle(path, old, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "client", "settings.tsx"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if SyncBundle(path, next, true, nil) == nil || SyncBundle(path, next, false, nil) == nil {
		t.Fatal("replaced or removed an edited dropped file")
	}
	if b, _ := os.ReadFile(filepath.Join(path, "client", "settings.tsx")); string(b) != "mine" {
		t.Fatal("changed an edited file")
	}
}

// An upgrade that stops halfway keeps the old receipt; the files it already
// wrote have the new content, so the next run finishes it.
func TestFailedUpgradeRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "takt")
	old := fstest.MapFS{"a.ts": {Data: []byte("1")}, "client/b.tsx": {Data: []byte("1")}}
	next := fstest.MapFS{"a.ts": {Data: []byte("2")}, "client/b.tsx": {Data: []byte("2")}}
	if err := SyncBundle(path, old, true, nil); err != nil {
		t.Fatal(err)
	}
	if SyncBundle(path, flaky{next, map[string]bool{}}, true, nil) == nil {
		t.Fatal("upgrade should fail")
	}
	if b, _ := os.ReadFile(filepath.Join(path, "a.ts")); string(b) != "2" {
		t.Fatalf("a.ts is %q", b)
	}
	if err := SyncBundle(path, next, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := SyncBundle(path, next, false, nil); err != nil {
		t.Fatal(err)
	}
}

// The same from an earlier receipt, whose digest the half-new files no
// longer match.
func TestFailedUpgradeFromEarlierReceiptRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "takt")
	earlierInstall(t, path, fstest.MapFS{"a.ts": {Data: []byte("1")}, "client/b.tsx": {Data: []byte("1")}})
	next := fstest.MapFS{"a.ts": {Data: []byte("2")}, "client/b.tsx": {Data: []byte("2")}}
	if SyncBundle(path, flaky{next, map[string]bool{}}, true, nil) == nil {
		t.Fatal("upgrade should fail")
	}
	if err := SyncBundle(path, next, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := SyncBundle(path, next, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("removal left files")
	}
}

// A file only the receipt names is checked for linked folders as well.
func TestDroppedFileRefusesLinkedFolders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "takt")
	old := fstest.MapFS{"index.ts": {Data: []byte("a")}, "client/x/settings.tsx": {Data: []byte("s")}}
	next := fstest.MapFS{"index.ts": {Data: []byte("b")}}
	if err := SyncBundle(path, old, true, nil); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(dir, "elsewhere")
	if err := os.Rename(filepath.Join(path, "client"), elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(path, "client")); err != nil {
		t.Skip(err)
	}
	if SyncBundle(path, next, true, nil) == nil || SyncBundle(path, next, false, nil) == nil {
		t.Fatal("followed a linked folder")
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "x", "settings.tsx")); err != nil {
		t.Fatal("removed a file outside the mod")
	}
}

func TestReceiptRefusesOddLines(t *testing.T) {
	sum := strings.Repeat("0", 64)
	for _, text := range []string{
		receiptHeader + sum + "  ..\\..\\x\n",
		receiptHeader + sum + "  ../x\n",
		receiptHeader + sum + "  /x\n",
		"takt receipt 3\n" + sum + "  main.js\n",
	} {
		path := filepath.Join(t.TempDir(), "takt")
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, receipt), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		for _, install := range []bool{true, false} {
			err := SyncBundle(path, fstest.MapFS{"main.js": {Data: []byte("x")}}, install, nil)
			if err == nil || !strings.Contains(err.Error(), "unexpected installer receipt") {
				t.Fatalf("%q: %v", text, err)
			}
		}
	}
}
