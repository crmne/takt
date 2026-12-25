package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestHerdrReports(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux recovery")
	}
	home, _ := agentsHome(t, "agy", "agent", "opencode", "amp", "copilot", "pi", "hc")
	t.Setenv("COPILOT_HOME", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".state"))
	write(t, filepath.Join(home, ".gemini/config/hooks.json"), `{"personal":{"SessionStart":[{"command":"mine"}]}}`)
	write(t, filepath.Join(home, ".cursor/hooks.json"), `{"version":1,"hooks":{"sessionStart":[{"command":"mine"}]}}`)
	takt := fakeTakt(t, home)
	if _, ok := checkHerdrReports(home); ok {
		t.Fatal("missing reports passed")
	}
	for _, tc := range []struct {
		exe string
		n   int
	}{{"/opt/one/takt", 5}, {"/opt/one/takt", 0}, {"/opt/a b/takt", 5}, {takt, 5}, {"", 5}, {"", 0}} {
		got, notes := HerdrReports(home, tc.exe)
		if len(notes) != 0 || len(got) != tc.n {
			t.Fatalf("%q: %v %v", tc.exe, got, notes)
		}
		if lines, ok := checkHerdrReports(home); len(lines) != 5 || ok != (tc.exe == takt) {
			t.Fatalf("reports for %s: %v", tc.exe, lines)
		}
		for _, f := range resumeFiles(home) {
			data, _ := os.ReadFile(f.path)
			if (tc.exe != "") != strings.Contains(string(data), "herdr-resume") {
				t.Fatalf("incorrect hook in %s", f.path)
			}
			if (f.provider == "cursor" || f.provider == "agy") && !strings.Contains(string(data), "mine") {
				t.Fatalf("lost user hook in %s", f.path)
			}
		}
	}
}

// A Takt from before Antigravity's second event installed one hook. An
// update adds the other, with the same takt, and leaves the rest alone.
func TestRefreshAddsTheAntigravityHook(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux recovery")
	}
	home, _ := agentsHome(t, "agy")
	p := filepath.Join(home, ".gemini/config/hooks.json")
	old := `{"personal":{"PreInvocation":[{"command":"mine"}]},"takt-herdr":{"SessionStart":[{"command":"/opt/one/takt hook herdr-resume","type":"command"}]}}`
	write(t, p, old)
	f := resumeFile{"agy", p}
	if f.ready() {
		t.Fatal("one hook of two passed")
	}
	for range 2 {
		RefreshHerdrReports(home)
		data, _ := os.ReadFile(p)
		if n := strings.Count(string(data), "/opt/one/takt hook herdr-resume"); n != 2 || !strings.Contains(string(data), "mine") {
			t.Fatalf("%d hooks: %s", n, data)
		}
	}
	if changed, err := f.edit(""); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if data, _ := os.ReadFile(p); strings.Contains(string(data), "takt") || !strings.Contains(string(data), "mine") {
		t.Fatalf("after removal: %s", data)
	}
	for _, theirs := range []string{`{"personal":{}}`, `{"takt-herdr":{"SessionStart":[{"command":"mine"}]}}`} {
		write(t, p, theirs)
		RefreshHerdrReports(home)
		if data, _ := os.ReadFile(p); string(data) != theirs {
			t.Fatalf("an update installed a hook nobody asked for: %s", data)
		}
	}
}

// After a reboot every agent starts in the same second. None may read a file
// another is halfway through writing, and lose the person's own hooks.
func TestRefreshFromManyAgentsAtOnce(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux recovery")
	}
	home, _ := agentsHome(t, "agy")
	real := filepath.Join(home, "dotfiles/hooks.json")
	p := filepath.Join(home, ".gemini/config/hooks.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	mine := strings.Repeat("x", 1<<20)
	for range 20 {
		write(t, real, `{"personal":{"Stop":[{"command":"`+mine+`"}]},"takt-herdr":{"SessionStart":[{"command":"/opt/one/takt hook herdr-resume"}]}}`)
		_ = os.Remove(p)
		if err := os.Symlink(real, p); err != nil {
			t.Fatal(err)
		}
		var agents, reader sync.WaitGroup
		done := make(chan struct{})
		reader.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
					if data, _ := os.ReadFile(p); !json.Valid(data) {
						t.Errorf("read %d bytes of a file being written", len(data))
						return
					}
				}
			}
		})
		for range 13 {
			agents.Go(func() { RefreshHerdrReports(home) })
		}
		agents.Wait()
		close(done)
		reader.Wait()
		data, _ := os.ReadFile(real)
		if !strings.Contains(string(data), mine) || strings.Count(string(data), "herdr-resume") != 2 {
			t.Fatalf("%d bytes left, %d hooks", len(data), strings.Count(string(data), "herdr-resume"))
		}
		if fi, err := os.Lstat(p); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatal("replaced the person's link", err)
		}
	}
}

func TestHerdrReportsRespectPersonalFiles(t *testing.T) {
	home := t.TempDir()
	for _, tc := range []struct{ provider, content string }{{"amp", "my plugin"}, {"opencode", "my plugin"}, {"agy", `{"takt-herdr":{"enabled":false}}`}, {"cursor", "invalid"}, {"copilot", `{"hooks":1}`}} {
		f := resumeFile{tc.provider, filepath.Join(home, tc.provider)}
		write(t, f.path, tc.content)
		for _, exe := range []string{"/opt/takt", ""} {
			if changed, _ := f.edit(exe); changed {
				t.Fatal("overwrote personal file", f.provider)
			}
			got, _ := os.ReadFile(f.path)
			if string(got) != tc.content {
				t.Fatal("changed personal file", f.provider)
			}
		}
	}
}
