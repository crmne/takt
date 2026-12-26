package coord

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"takt.now/takt/internal/model"
)

// A --here test or build in a project with an image, naming nothing only
// this machine has, gets the hint; anything else stays quiet.
func TestHereHint(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths")
	}
	withImage, _ := filepath.EvalSymlinks(t.TempDir())
	if out, err := exec.Command("git", "-C", withImage, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(withImage, "Dockerfile"), []byte("FROM debian\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	noImage := t.TempDir()
	if out, err := exec.Command("git", "-C", noImage, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	sub := filepath.Join(withImage, "crates", "app")

	for _, c := range []struct {
		name    string
		job     model.Job
		hinting bool
	}{
		{"cargo test", model.Job{Here: true, WorkDir: withImage, Command: "cargo test --lib experiment_shots"}, true},
		{"bash -lc go test", model.Job{Here: true, WorkDir: withImage, Command: `bash -lc 'go test ./...'`}, true},
		{"as takt run quotes it", model.Job{Here: true, WorkDir: withImage, Command: `'go' 'test' './...'`}, true},
		{"path in the checkout", model.Job{Here: true, WorkDir: sub, Command: "cd " + withImage + "/crates && cargo build ../Cargo.toml"}, true},
		{"bin/ci", model.Job{Here: true, WorkDir: withImage, Command: "bin/ci"}, true},
		{"rails test", model.Job{Here: true, WorkDir: withImage, Command: "bin/rails test test/models"}, true},
		{"not --here", model.Job{WorkDir: withImage, Command: "cargo test"}, false},
		{"not a test", model.Job{Here: true, WorkDir: withImage, Command: "bin/dev"}, false},
		{"a dev server, quoted", model.Job{Here: true, WorkDir: withImage, Command: `'npm' 'run' 'dev'`}, false},
		{"a dev server", model.Job{Here: true, WorkDir: withImage, Command: "npm run dev"}, false},
		{"another worktree", model.Job{Here: true, WorkDir: withImage, Command: "cd /home/someone/other-worktree && cargo test"}, false},
		{"a scratchpad script", model.Job{Here: true, WorkDir: withImage, Command: "bash /tmp/scratch/run-tests.sh && cargo test"}, false},
		{"a variable", model.Job{Here: true, WorkDir: withImage, Command: `bash -lc "cd $W && cargo test"`}, false},
		{"a home path", model.Job{Here: true, WorkDir: withImage, Command: "~/bin/helper && go test ./..."}, false},
		{"outside by ..", model.Job{Here: true, WorkDir: withImage, Command: "make -C ../lib test"}, false},
		{"a local service", model.Job{Here: true, WorkDir: withImage, Command: "npm test", Env: []string{"BASE_URL=http://localhost:3000"}}, false},
		{"a feature", model.Job{Here: true, WorkDir: withImage, Command: "cargo test", Needs: model.Needs{Features: []string{"cuda"}}}, false},
		{"no image", model.Job{Here: true, WorkDir: noImage, Command: "cargo test"}, false},
		{"no repository", model.Job{Here: true, WorkDir: t.TempDir(), Command: "cargo test"}, false},
	} {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if got := HereHint(c.job) != ""; got != c.hinting {
			t.Errorf("%s: hint %v, want %v", c.name, got, c.hinting)
		}
	}
}
