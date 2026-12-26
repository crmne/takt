package coord

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/gitship"
	"takt.now/takt/internal/model"
)

// A machine reads other machines' snapshot names in the fleet's status. It
// can't put other code under one: the job queued with it would run that
// code, with its secrets, on a machine that trusts its submitter.
func TestAMachineCantReplaceAnotherJobsSnapshot(t *testing.T) {
	t.Setenv("GIT_CONFIG_PARAMETERS", "'gc.auto=0' 'maintenance.auto=false'")
	c, cfg := remoteFleet(t)
	if err := c.store.UpsertMachine(model.Machine{Name: cfg.Name, OS: "linux", Features: []string{"linux"}, SubmitOff: true}); err != nil {
		t.Fatal(err)
	}
	cl := NewRemoteClient(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	commit := func(repo, content string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "run.sh"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		sha, err := gitship.SnapshotCommit(repo)
		if err != nil {
			t.Fatal(err)
		}
		return sha
	}
	repo := gitRepo(t, map[string]string{"run.sh": "echo ours\n"})
	const id, ref = "app-12345678", "refs/takt/snap-1"
	bare := filepath.Join(c.stateDir, "repos", id+".git")
	ours := commit(repo, "echo ours, changed\n")
	for _, r := range []string{ref, ref + "-base"} {
		if err := gitship.PushSnapshot(repo, bare, r, ours); err != nil { // from the coordinator's own machine
			t.Fatal(err)
		}
	}
	intact := func(after string) {
		t.Helper()
		for _, r := range []string{ref, ref + "-base"} {
			if sha, err := gitship.RefCommit(bare, r); err != nil || sha != ours {
				t.Fatalf("after %s, %s is %s (%v), want %s", after, r, sha, err, ours)
			}
		}
	}

	// New commits under the name, in a bundle.
	theirs := commit(repo, "echo theirs\n")
	for _, r := range []string{ref, ref + "-base"} {
		if err := cl.PushSnapshot(ctx, repo, id, r, theirs); err == nil || !strings.Contains(err.Error(), "never replaced") {
			t.Errorf("a bundle for the taken %s: %v", r, err)
		}
	}
	intact("a bundle")
	// A commit the coordinator has already, by name only.
	if err := cl.PushSnapshot(ctx, repo, id, "refs/takt/snap-2", theirs); err != nil {
		t.Fatalf("a snapshot of its own: %v", err)
	}
	if err := cl.PushSnapshot(ctx, repo, id, ref, theirs); err == nil || !strings.Contains(err.Error(), "never replaced") {
		t.Errorf("another commit for the taken name: %v", err)
	}
	intact("a new name for a commit")
	// The same name in other letters is the same file on a Mac's disk.
	if err := cl.PushSnapshot(ctx, repo, id, "refs/takt/SNAP-1", theirs); err == nil {
		t.Error("a name in capitals was taken")
	}
	intact("a name in capitals")
	// The same snapshot again, as after a dropped connection, is fine.
	if err := cl.PushSnapshot(ctx, repo, id, "refs/takt/snap-2", theirs); err != nil {
		t.Errorf("the same snapshot again: %v", err)
	}
}

// What ships is the commit the job was submitted with, or nothing.
func TestAJobShipsOnlyTheCommitItWasSubmittedWith(t *testing.T) {
	f := newShipFleet(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	first, err := gitship.RefCommit(f.store, "refs/takt/snap-1")
	if err != nil {
		t.Fatal(err)
	}
	job := model.Job{RepoID: f.id, SnapshotRef: "refs/takt/snap-1", GitCommit: first}
	with := job
	with.With = []model.WithRepo{{Path: "lib", RepoID: f.id, SnapshotRef: "refs/takt/snap-1-with-1", Commit: first}}
	other := f.commit("other")
	point := func(ref, sha string) {
		t.Helper()
		if out, err := exec.Command("git", "-C", f.store, "update-ref", ref, sha).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	point("refs/takt/snap-1-with-1", other)
	if err := f.c.shipBundle(ctx, f.m, with); err == nil || !strings.Contains(err.Error(), "isn't the commit") {
		t.Errorf("another commit for --with: %v", err)
	}
	if f.mirrorRef("refs/takt/snap-1") != "" || f.mirrorRef("refs/takt/snap-1-with-1") != "" {
		t.Error("part of the job reached the worker")
	}
	point("refs/takt/snap-1", other)
	if err := f.c.shipBundle(ctx, f.m, job); err == nil || !strings.Contains(err.Error(), "isn't the commit") {
		t.Errorf("another commit for the job: %v", err)
	}
	if got := f.mirrorRef("refs/takt/snap-1"); got != "" {
		t.Errorf("the worker got %s", got)
	}
	point("refs/takt/snap-1", first)
	if err := f.c.shipBundle(ctx, f.m, job); err != nil {
		t.Errorf("its own commit: %v", err)
	}
	if got := f.mirrorRef("refs/takt/snap-1"); got != first {
		t.Errorf("the worker got %q, want %s", got, first)
	}
}
