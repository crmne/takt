package coord

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/discover"
	"takt.now/takt/internal/link"
)

func newFleet(t *testing.T) *Coordinator {
	t.Helper()
	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func heard(t *testing.T, found ...discover.Coordinator) {
	t.Helper()
	was := findFleets
	findFleets = func(context.Context) []discover.Coordinator { return found }
	t.Cleanup(func() { findFleets = was })
}

// Two coordinators on one network: each says so, never of itself, until the
// other is gone or kept apart on purpose, which a restart remembers.
func TestACoordinatorNoticesAnotherFleet(t *testing.T) {
	c := newFleet(t)
	c.linkPin = "sha256//mine="
	heard(t,
		discover.Coordinator{Name: "nuc", Addr: "10.0.0.1:7743", Pin: "sha256//mine="},
		discover.Coordinator{Name: "chalk", Addr: "10.0.0.2:7743", Pin: "sha256//a/b+c="},
		discover.Coordinator{Name: "x; rm -rf ~", Addr: "10.0.0.3:7743", Pin: "sha256//bad="})
	now := time.Now()
	c.lookForFleets(context.Background(), now)
	st, err := c.status()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.OtherFleets) != 1 || st.OtherFleets[0].Name != "chalk" || !strings.HasPrefix(st.OtherFleets[0].MergeCommand, "takt fleet merge ") {
		t.Fatalf("other fleets %+v", st.OtherFleets)
	}
	heard(t)
	c.lookForFleets(context.Background(), now.Add(otherFleetsEvery))
	if len(c.OtherFleets()) != 1 {
		t.Fatal("one missed look dropped it")
	}
	c.lookForFleets(context.Background(), now.Add(time.Hour))
	if got := c.OtherFleets(); len(got) != 0 {
		t.Fatalf("still says so when it is gone: %+v", got)
	}

	heard(t, discover.Coordinator{Name: "chalk", Addr: "10.0.0.2:7743", Pin: "sha256//a/b+c="})
	c.lookForFleets(context.Background(), now)
	if err := c.KeepSeparate("nobody"); err == nil {
		t.Fatal("kept a fleet apart that isn't there")
	}
	if err := c.KeepSeparate("chalk"); err != nil {
		t.Fatal(err)
	}
	if got := c.OtherFleets(); len(got) != 0 {
		t.Fatalf("still mentions a fleet kept apart: %+v", got)
	}
	again, err := New(Config{StateDir: c.stateDir + "/again"})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	again.stateDir = c.stateDir
	again.lookForFleets(context.Background(), now)
	if got := again.OtherFleets(); len(got) != 0 {
		t.Fatalf("forgot after a restart: %+v", got)
	}
}

// The installer keeps a fleet apart by its key, over the API.
func TestKeepSeparateByKey(t *testing.T) {
	c := newFleet(t)
	if err := c.KeepSeparate("sha256//a/b+c="); err != nil {
		t.Fatal(err)
	}
	heard(t, discover.Coordinator{Name: "chalk", Addr: "10.0.0.2:7743", Pin: "sha256//a/b+c="})
	c.lookForFleets(context.Background(), time.Now())
	if got := c.OtherFleets(); len(got) != 0 {
		t.Fatalf("mentions it: %+v", got)
	}
}

// One approval lets a merging fleet's machines in, each only under its own
// name and with its settings; one this fleet has already is left alone.
func TestAFleetMergesWithOneApproval(t *testing.T) {
	into, from := newFleet(t), newFleet(t)
	port := serveLink(t, into)
	linkWorker(t, into, "flow", false)

	moved := make(chan link.WorkerConfig, 1)
	calls := testWorkerCalls("mini")
	calls["move-to"] = func(_ context.Context, _ []string, in io.Reader, _ io.Writer) (any, error) {
		var cfg link.WorkerConfig
		err := json.NewDecoder(in).Decode(&cfg)
		moved <- cfg
		return nil, err
	}
	linkWorkerCalls(t, from, "mini", false, calls)

	ctx := context.Background()
	addr := "127.0.0.1:" + port
	req := PairRequest{Machine: "chalk", OS: "linux", RunJobs: true, Fleet: "sha256//from=", With: []PairMachine{{Name: "mini", RunJobs: false, AutoSleep: true}, {Name: "flow", RunJobs: true}}}
	id, code, err := AskToJoin(ctx, addr, into.linkPin, "nuc", req)
	if err != nil {
		t.Fatal(err)
	}
	st, err := into.status()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Pairs) != 1 || len(st.Pairs[0].With) != 1 || st.Pairs[0].With[0] != "mini" {
		t.Fatalf("whoever approves sees %+v", st.Pairs)
	}
	if a := into.pollPair(id); a.Token != "" || len(a.With) != 0 {
		t.Fatalf("tokens before approval: %+v", a)
	}
	if _, err := into.DecidePair(code, true); err != nil {
		t.Fatal(err)
	}
	a := into.pollPair(id)
	if a.State != "approved" || a.Token == "" || len(a.With) != 1 || a.With["mini"] == "" {
		t.Fatalf("answer %+v", a)
	}
	if m, ok, _ := into.store.GetMachine("mini"); !ok || !m.AutoSleep {
		t.Fatalf("mini's settings: %+v", m)
	}

	cfg := func(name string) link.WorkerConfig {
		return link.WorkerConfig{URL: "https://" + addr, Token: a.With["mini"], Pin: into.linkPin, Name: name}
	}
	stayed := from.MoveWorkers(ctx, map[string]link.WorkerConfig{"mini": cfg("mini"), "away": cfg("away")})
	if stayed["mini"] != "" || stayed["away"] == "" {
		t.Fatalf("moved: %+v", stayed)
	}
	if got := <-moved; got.Token != a.With["mini"] || got.Pin != into.linkPin {
		t.Fatal("mini was sent elsewhere")
	}
	joinWith(t, into, "mini", a.With["mini"])
	if m, _, _ := into.store.GetMachine("mini"); m.PausedSince.IsZero() {
		t.Fatal("a machine that ran no jobs runs them after the merge")
	}
}

// Only a merging fleet brings machines, each named properly and once.
func TestAPairRequestCantSmuggleMachines(t *testing.T) {
	c := newFleet(t)
	commit := PairCommit("n")
	for _, r := range []PairRequest{
		{Machine: "a", Commit: commit, With: []PairMachine{{Name: "b"}}},
		{Machine: "a", Fleet: "p", With: []PairMachine{{Name: "b"}}},
		{Machine: "a", Commit: commit, Fleet: "p", With: []PairMachine{{Name: "a"}}},
		{Machine: "a", Commit: commit, Fleet: "p", With: []PairMachine{{Name: "b"}, {Name: "b"}}},
		{Machine: "a", Commit: commit, Fleet: "p", With: []PairMachine{{Name: "<b>"}}},
		{Machine: "a", Commit: commit, Fleet: "p", With: make([]PairMachine, maxPairWith+1)},
	} {
		if _, err := c.askPair(r, "10.0.0.9"); err == nil {
			t.Errorf("took %+v", r)
		}
	}
}

func TestDashboardShowsOtherFleets(t *testing.T) {
	for _, want := range []string{"fleets.map(fleetItem)", "${esc(f.merge_command)}", "data-separate=", ", and brings ${esc(andList(p.with))}"} {
		if !strings.Contains(string(dashboardHTML), want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
}

// Started at boot before the network, a coordinator announces itself once
// that is up.
func TestAdvertisingTriesAgain(t *testing.T) {
	c := newFleet(t)
	c.linkPort = "7743"
	wasA, wasR := advertise, advertiseRetry
	defer func() { advertise, advertiseRetry = wasA, wasR }()
	advertiseRetry = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	tries := 0
	advertise = func(ctx context.Context, _ discover.Advert) error {
		if tries++; tries < 3 {
			return errors.New("no such device")
		}
		cancel()
		return nil
	}
	c.AdvertiseOnLAN(ctx)
	if tries != 3 {
		t.Fatalf("%d tries", tries)
	}
}
