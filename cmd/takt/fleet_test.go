package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/coord"
	"takt.now/takt/internal/model"
)

// The installer asks before it starts a second fleet: no is the default,
// for --yes too, and --separate says it is meant.
func TestTheInstallerAsksBeforeASecondFleet(t *testing.T) {
	nuc := []offer{{name: "nuc", addr: "10.0.0.1:7743"}}
	for _, c := range []struct {
		name     string
		offers   []offer
		w        wizard
		answer   string
		may, say bool
	}{
		{"no fleet here", nil, wizard{}, "", true, false},
		{"enter", nuc, wizard{}, "\n", false, true},
		{"yes", nuc, wizard{}, "y\n", true, true},
		{"nobody to ask", nuc, wizard{yes: true}, "", false, true},
		{"--separate", nuc, wizard{yes: true, separate: true}, "", true, false},
	} {
		var out bytes.Buffer
		w := c.w
		w.in, w.out = bufio.NewReader(strings.NewReader(c.answer)), &out
		if got := w.mayStartFleet(c.offers); got != c.may || strings.Contains(out.String(), "nuc") != c.say {
			t.Errorf("%s: %v, said %q", c.name, got, out.String())
		}
	}
}

// A merge refuses while the fleet has jobs, and takes along the connected
// machines with their settings.
func TestWhatAMergeTakes(t *testing.T) {
	var st model.StatusSummary
	if got := unfinished(st); got != "" {
		t.Fatalf("an idle fleet has %q", got)
	}
	for _, m := range []model.Machine{
		{Name: "chalk", Coordinator: true, Online: true},
		{Name: "mini", OS: "darwin", Online: true, AutoSleep: true, PausedSince: time.Now()},
		{Name: "air"},
	} {
		st.Machines = append(st.Machines, model.MachineStatus{Machine: m})
	}
	self, with, left := mergeMachines(st)
	if self.Name != "chalk" || !self.RunJobs || len(with) != 1 || with[0].Name != "mini" || with[0].RunJobs || !with[0].AutoSleep || len(left) != 1 || left[0] != "air" {
		t.Fatalf("self %+v, with %+v, left %v", self, with, left)
	}
	st.Queued = []model.Job{{ID: "20261228-1", Kind: "tests", State: model.StateQueued}}
	if got := unfinished(st); !strings.Contains(got, "20261228-1  tests") {
		t.Fatalf("said %q", got)
	}
}

// Machines that left the old fleet for the new one earlier need nothing.
func TestAMergeSaysWhichMachinesAreMissing(t *testing.T) {
	left := []string{"flow", "zenbook", "air"}
	if got := notMoved(left, []string{"nuc", "flow", "zenbook"}, "nuc"); got != "takt: in nuc's fleet already: flow and zenbook\ntakt: not in nuc's fleet: air. To add one, run the installer there.\n" {
		t.Fatalf("said %q", got)
	}
	if got := notMoved(left, left, "nuc"); strings.Contains(got, "installer") {
		t.Fatalf("said %q", got)
	}
	if got := notMoved(left, nil, "nuc"); !strings.Contains(got, "couldn't check") {
		t.Fatalf("said %q", got)
	}
}

func TestPlanMerge(t *testing.T) {
	p := planMerge(offer{name: "nuc", addr: "10.0.0.1:7743", pin: "sha256//k="}, "chalk", coord.PairAnswer{Token: "a", URLs: []string{"https://nuc.local:7743"}, With: map[string]string{"mini": "b"}})
	if p.Self.Name != "chalk" || p.Self.Token != "a" || p.Self.URL != "https://10.0.0.1:7743" || len(p.Self.URLs) != 2 || p.Workers["mini"].Token != "b" || p.Workers["mini"].Name != "mini" || p.Workers["mini"].Pin != "sha256//k=" {
		t.Fatalf("plan %+v", p)
	}
}

func TestMergeTakesItsNameFirstOrLast(t *testing.T) {
	for _, args := range [][]string{{"nuc", "--yes", "--name", "box"}, {"--yes", "--name", "box", "nuc"}} {
		fs := newFlags("fleet merge")
		o := defineMergeFlags(fs)
		if err := fs.Parse(nameLast(args)); err != nil {
			t.Fatal(err)
		}
		if fs.NArg() != 1 || fs.Arg(0) != "nuc" || !*o.yes || *o.name != "box" {
			t.Errorf("%v: %v, yes %v, name %q", args, fs.Args(), *o.yes, *o.name)
		}
	}
}
