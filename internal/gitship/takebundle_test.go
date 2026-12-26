package gitship

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A bundle's names are whatever its sender wrote. None of them reaches a
// snapshot that is there already, or anything outside refs/takt.
func TestATakenBundleOnlyAddsSnapshots(t *testing.T) {
	t.Setenv("GIT_CONFIG_PARAMETERS", "'gc.auto=0' 'maintenance.auto=false'")
	tmp := t.TempDir()
	repo, bare := filepath.Join(tmp, "repo"), filepath.Join(tmp, "store.git")
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(repo, "init", "-q")
	git(repo, "commit", "-q", "--allow-empty", "-m", "ours")
	ours := git(repo, "rev-parse", "HEAD")
	const taken = "refs/takt/snap-1"
	if err := PushSnapshot(repo, bare, taken, ours); err != nil {
		t.Fatal(err)
	}
	git(repo, "commit", "-q", "--allow-empty", "-m", "theirs")
	theirs := git(repo, "rev-parse", "HEAD")
	refs := func() string { return git(bare, "for-each-ref", "--format=%(refname) %(objectname)") }
	before := refs()

	// The bundle git makes for a harmless name, with another name in it.
	const harmless = "refs/takt/snap-2"
	git(repo, "update-ref", harmless, theirs)
	good := filepath.Join(tmp, "good.bundle")
	git(repo, "bundle", "create", "-q", good, harmless)
	data, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		taken,
		"refs/takt/x:" + taken,
		"+refs/takt/x:" + taken,
		"refs/takt/SNAP-1",
		"refs/takt/a/b",
		"refs/heads/main",
		"--upload-pack=x",
	} {
		bad := filepath.Join(tmp, "bad.bundle")
		if err := os.WriteFile(bad, bytes.Replace(data, []byte(" "+harmless+"\n"), []byte(" "+name+"\n"), 1), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := TakeBundle(bare, bad); err == nil {
			t.Errorf("a bundle for %q was taken", name)
		}
		if now := refs(); now != before {
			t.Fatalf("a bundle for %q changed the store's refs:\n%s\nwere\n%s", name, now, before)
		}
	}

	// All of a request's names or none.
	if err := TakeBundle(bare, good); err != nil {
		t.Fatalf("a new snapshot: %v", err)
	}
	if sha, _ := RefCommit(bare, harmless); sha != theirs {
		t.Fatalf("%s is %q, want %s", harmless, sha, theirs)
	}
	if err := AddRefs(bare, []Ref{{"refs/takt/snap-3", theirs}, {taken, theirs}}); err == nil {
		t.Error("a taken name went through beside a new one")
	}
	if sha := refSHA(bare, "refs/takt/snap-3"); sha != "" {
		t.Error("half of a refused request was kept")
	}
	if err := AddRefs(bare, []Ref{{harmless, theirs}, {"refs/takt/snap-3", ours}}); err != nil {
		t.Errorf("the same name and commit again: %v", err)
	}
}
