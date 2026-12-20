package paseo

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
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

// A stand-in paseo CLI records its arguments and lists the plugins in list.json.
func fakePaseo(t *testing.T) (log, list string) {
	bin := t.TempDir()
	log, list = filepath.Join(bin, "calls"), filepath.Join(bin, "list.json")
	name, script := "paseo", "#!/bin/sh\necho \"$*\" >> '"+log+"'\nif [ \"$2\" = ls ]; then cat '"+list+"' || exit 1; fi\n"
	if runtime.GOOS == "windows" {
		// npm installs the Paseo CLI as paseo.cmd, a batch file.
		name, script = "paseo.cmd", "@echo off\r\necho %*>>\""+log+"\"\r\nif \"%2\"==\"ls\" (type \""+list+"\" || exit /b 1)\r\n"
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
	home := t.TempDir()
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
	if _, err := os.Stat(filepath.Join(path, "client", "screen.tsx")); err != nil {
		t.Fatal(err)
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
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left the plugin folder behind")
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
