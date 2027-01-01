package paseo

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"takt.now/takt/extensions/herdr/desktop"
)

// The installed plugin must carry every module its entries can import, and
// nothing else from this folder: no Go files, tests or development files.
func TestBundleHasEveryModule(t *testing.T) {
	var want, got []string
	err := fs.WalkDir(os.DirFS("."), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		dir, _, nested := strings.Cut(name, "/")
		if nested && (dir == "client" || dir == "server" || dir == "shared") || strings.HasPrefix(name, "index.") {
			want = append(want, name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, "OVERVIEW.md", "icon.png", "paseo-plugin.json")
	if err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			got = append(got, name)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("embedded %v, want %v", got, want)
	}
	var manifest struct {
		ID           string
		Icon         string
		Requirements map[string]string
	}
	b, _ := files.ReadFile("paseo-plugin.json")
	if err := json.Unmarshal(b, &manifest); err != nil || manifest.ID != id || manifest.Icon != "icon.png" || manifest.Requirements["paseo"] == "" {
		t.Fatal(err, manifest)
	}
}

// Paseo and Orca each install their plugin from its folder alone, so both carry
// Herdr's provider icons.
func TestProviderIconsMatchOrca(t *testing.T) {
	icons := func(dir string) map[string]string {
		paths, err := filepath.Glob(filepath.Join(dir, "*.svg"))
		if err != nil || len(paths) == 0 {
			t.Fatal(dir, err)
		}
		found := map[string]string{}
		for _, path := range paths {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			found[filepath.Base(path)] = string(b)
		}
		return found
	}
	if !maps.Equal(icons("client/providers"), icons("../orca/images/providers")) {
		t.Fatal("client/providers and ../orca/images/providers hold different icons")
	}
}

// A stand-in paseo CLI records its arguments, with the folder that install's
// "." means and any PASEO_HOST, and lists the plugins in list.json.
func fakePaseo(t *testing.T) (log, list string) {
	bin := t.TempDir()
	log, list = filepath.Join(bin, "calls"), filepath.Join(bin, "list.json")
	name, script := "paseo", "#!/bin/sh\ncase \"$2 $3\" in \"install .\") set -- plugin install \"$PWD\";; esac\n"+
		"echo \"$*${PASEO_HOST:+ on $PASEO_HOST}\" >> '"+log+"'\nif [ \"$2\" = ls ]; then cat '"+list+"' || exit 1; fi\n"
	if runtime.GOOS == "windows" {
		// npm installs the Paseo CLI as paseo.cmd, a batch file.
		// !CD! is read after the line is parsed, so an & in it is only text.
		name, script = "paseo.cmd", "@echo off\r\nsetlocal enabledelayedexpansion\r\nset \"args=%*\"\r\n"+
			"if \"%2 %3\"==\"install .\" set \"args=plugin install !CD!\"\r\nif defined PASEO_HOST set \"args=!args! on !PASEO_HOST!\"\r\n"+
			"echo !args!>>\""+log+"\"\r\nif \"%2\"==\"ls\" (type \""+list+"\" || exit /b 1)\r\n"
	}
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// A developer's PASEO_HOST would make Configure refuse; one test sets it on purpose.
	t.Setenv("PASEO_HOST", "")
	home := filepath.Join(t.TempDir(), "a&b")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	return log, list
}

func TestInstallUpgradeAndRemove(t *testing.T) {
	log, list := fakePaseo(t)
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "takt", "paseo")
	calls := func() string {
		b, _ := os.ReadFile(log)
		os.Remove(log)
		return strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
	}
	// The shape of paseo plugin ls --json in Paseo 0.22.1.
	status := "running"
	listed := func(p, kind string) {
		b, _ := json.Marshal([]map[string]any{
			{"id": "other", "path": "/elsewhere", "status": "running"},
			{"id": id, "path": p, "enabled": status != "disabled", "status": status, "installation": map[string]any{"identity": map[string]any{"kind": kind, "path": p}}},
		})
		if err := os.WriteFile(list, b, 0600); err != nil {
			t.Fatal(err)
		}
	}

	if err := Configure(true); err != nil {
		t.Fatal(err)
	}
	if got := calls(); got != "plugin ls --json\nplugin install "+path {
		t.Fatalf("calls %q", got)
	}
	for _, name := range []string{"panel.tsx", "providers/claude.svg", "providers/LICENSES.md"} {
		if _, err := os.Stat(filepath.Join(path, "client", name)); err != nil {
			t.Fatal(err)
		}
	}

	// After an upgrade Paseo recompiles the same directory.
	listed(path, "directory")
	if err := Configure(true); err != nil {
		t.Fatal(err)
	}
	if got := calls(); got != "plugin ls --json\nplugin reload takt" {
		t.Fatalf("calls %q", got)
	}

	// Paseo 0.22.1 refuses to reload a disabled plugin; turning it on loads the new files.
	status = "disabled"
	listed(path, "directory")
	if err := Configure(true); err != nil {
		t.Fatal(err)
	}
	if got := calls(); got != "plugin ls --json" {
		t.Fatalf("calls %q", got)
	}
	status = "running"

	// The files are here, so the daemon must be too.
	t.Setenv("PASEO_HOST", "remote:6767")
	if Configure(true) == nil || Configure(false) == nil {
		t.Fatal("followed PASEO_HOST to another daemon")
	}
	if got := calls(); got != "" {
		t.Fatalf("calls %q", got)
	}
	t.Setenv("PASEO_HOST", "")

	// A plugin from another source stays, and so do edited files.
	listed("/somewhere/else", "directory")
	if Configure(true) == nil || Configure(false) == nil {
		t.Fatal("replaced another Takt plugin")
	}
	listed(path, "git")
	if Configure(true) == nil || Configure(false) == nil {
		t.Fatal("replaced or removed a Takt plugin installed from Git")
	}
	if err := os.WriteFile(list, []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if Configure(true) == nil || Configure(false) == nil {
		t.Fatal("went ahead without reading the plugin list")
	}
	if _, err := os.Stat(filepath.Join(path, "index.server.ts")); err != nil {
		t.Fatal("removed the files while Paseo still lists a plugin")
	}
	calls()
	listed(path, "directory")
	edited := filepath.Join(path, "shared", "actions.ts")
	original, _ := os.ReadFile(edited)
	if err := os.WriteFile(edited, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if Configure(false) == nil {
		t.Fatal("removed edited files")
	}
	if err := os.WriteFile(edited, original, 0600); err != nil {
		t.Fatal(err)
	}
	calls()

	if err := Configure(false); err != nil {
		t.Fatal(err)
	}
	if got := calls(); got != "plugin ls --json\nplugin remove takt" {
		t.Fatalf("calls %q", got)
	}
	if left, _ := os.ReadDir(filepath.Dir(path)); len(left) != 1 || left[0].Name() != "paseo.lock" {
		t.Fatal("left more than the lock behind", left)
	}

	// Without an answer from Paseo, install stops and removal takes back the files.
	if err := Configure(true); err != nil {
		t.Fatal(err)
	}
	os.Remove(list)
	calls()
	if Configure(true) == nil {
		t.Fatal("installed without the Paseo CLI")
	}
	if err := Configure(false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left the plugin folder behind")
	}
}

// Paseo's list is read once no other install or removal is under way, so a
// removal doesn't act on the list from before an install.
func TestConfigureReadsTheListUnderTheLock(t *testing.T) {
	log, _ := fakePaseo(t)
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := desktop.LockBundle(filepath.Join(base, "takt", "paseo"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Configure(false) }()
	time.Sleep(200 * time.Millisecond)
	_, early := os.Stat(log)
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !os.IsNotExist(early) {
		t.Fatal("read the plugin list while another install held the lock")
	}
	if _, err := os.Stat(log); err != nil {
		t.Fatal("never read the plugin list", err)
	}
}

// The plugin's own requests bring its files to the running Takt and reload it
// once. Nothing is installed unasked, and Paseo may be missing.
func TestRefreshUpdatesTheInstalledPlugin(t *testing.T) {
	log, _ := fakePaseo(t)
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "takt", "paseo")
	entry := filepath.Join(path, "index.server.ts")
	outdated := func() {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := desktop.SyncBundle(path, fstest.MapFS{"index.server.ts": {Data: []byte("old")}, "gone.ts": {Data: []byte("old")}}, true, nil); err != nil {
			t.Fatal(err)
		}
	}
	is := func(want string) bool {
		b, _ := os.ReadFile(entry)
		return string(b) == want
	}
	current, _ := files.ReadFile("index.server.ts")
	reloads := func() int {
		b, _ := os.ReadFile(log)
		return strings.Count(string(b), "plugin reload takt")
	}

	outdated()
	t.Setenv("TAKT_PASEO_PLUGIN", "")
	Refresh()
	if !is("old") {
		t.Fatal("another panel updated the plugin")
	}
	t.Setenv("TAKT_PASEO_PLUGIN", "1")
	t.Setenv("PASEO_HOST", "remote:6767")
	Refresh()
	if _, err := os.Stat(filepath.Join(path, "gone.ts")); !is(string(current)) || !os.IsNotExist(err) {
		t.Fatal("the plugin wasn't updated")
	}
	// Refresh doesn't wait for the reload.
	for end := time.Now().Add(20 * time.Second); reloads() == 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	Refresh()
	time.Sleep(200 * time.Millisecond)
	if n := reloads(); n != 1 {
		t.Fatalf("%d reloads after one update", n)
	}

	// A deleted file comes back, and the plugin reloads for it. Windows also
	// reads PASEO_HOST from a variable in lower case.
	os.Unsetenv("PASEO_HOST")
	t.Setenv("paseo_host", "remote:6767")
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	Refresh()
	if !is(string(current)) {
		t.Fatal("a deleted file stayed away")
	}
	for end := time.Now().Add(20 * time.Second); reloads() == 1 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if n := reloads(); n != 2 {
		t.Fatalf("%d reloads after an update and a restored file", n)
	}
	if b, _ := os.ReadFile(log); strings.Contains(string(b), "remote") {
		t.Fatalf("reloaded another daemon's plugin: %s", b)
	}

	if err := os.WriteFile(entry, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	Refresh()
	if !is("mine") {
		t.Fatal("replaced an edited plugin")
	}

	t.Setenv("PATH", t.TempDir())
	outdated()
	Refresh()
	if !is(string(current)) {
		t.Fatal("needs the Paseo CLI to update the files")
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path + ".lock"); err != nil {
		t.Fatal(err)
	}
	Refresh()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	Refresh()
	left, _ := os.ReadDir(path)
	if beside, _ := os.ReadDir(filepath.Dir(path)); len(left) != 0 || len(beside) != 1 || reloads() != 2 {
		t.Fatal("installed the plugin unasked")
	}
}
