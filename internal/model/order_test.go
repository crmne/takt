package model

import (
	"strings"
	"testing"
	"time"
)

func names(ms []Machine) string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.Name
	}
	return strings.Join(out, ",")
}

// Machines list by group (working or ready, getting ready or needing setup,
// asleep, not used, offline or off), then in the order
// someone set, then the coordinator's own machine, then by name.
func TestSortMachinesGroupsThenTheSetOrder(t *testing.T) {
	now := time.Now()
	fleet := func() []Machine {
		return []Machine{
			{Name: "zeta", Online: true},
			{Name: "offline-mac", OfflineSince: now},
			{Name: "air", FileVault: true, ShutDownAt: now},
			{Name: "nuc", AsleepSince: now},
			{Name: "studio", Online: true, Readiness: []ReadyItem{{What: "macOS image", Blocking: true}}},
			{Name: "laptop", Online: true, Readiness: []ReadyItem{{What: "Docker", Fix: "sudo systemctl start docker", Blocking: true}}},
			{Name: "thinkpad", Online: true, PausedSince: now},
			{Name: "alpha", Online: true},
			{Name: "local", Coordinator: true, Online: true},
		}
	}
	id := func(m Machine) Machine { return m }

	// Never placed: the coordinator's machine first in its group, then by name.
	ms := fleet()
	SortMachines(ms, id, nil)
	if got, want := names(ms), "local,alpha,zeta,laptop,studio,nuc,thinkpad,air,offline-mac"; got != want {
		t.Fatalf("fallback order\n got %s\nwant %s", got, want)
	}

	// Placed machines come in their order within each group, before the
	// ones never placed; a name twice counts where it first appears, and a
	// name no machine has changes nothing.
	ms = fleet()
	SortMachines(ms, id, []string{"zeta", "gone", "studio", "offline-mac", "laptop", "zeta"})
	if got, want := names(ms), "zeta,local,alpha,studio,laptop,nuc,thinkpad,offline-mac,air"; got != want {
		t.Fatalf("set order\n got %s\nwant %s", got, want)
	}

	// A machine moves only when it changes group: zeta going offline drops
	// to the last group, keeping its place there.
	ms = fleet()
	ms[0].Online, ms[0].OfflineSince = false, now
	SortMachines(ms, id, []string{"zeta", "studio", "offline-mac", "laptop"})
	if got, want := names(ms), "local,alpha,studio,laptop,nuc,thinkpad,zeta,offline-mac,air"; got != want {
		t.Fatalf("after zeta went offline\n got %s\nwant %s", got, want)
	}

	// A State filled in already is the one that counts.
	ms = []Machine{{Name: "b", Online: true}, {Name: "a", Online: true, State: StateAsleep}}
	SortMachines(ms, id, nil)
	if got := names(ms); got != "b,a" {
		t.Fatalf("state given: %s", got)
	}
}

func TestMachineGroups(t *testing.T) {
	for state, want := range map[string]int{
		StateReady: 0, StateGettingReady: 1, StateNeedsSetup: 1, StateAsleep: 2,
		StateMachineStopped: 3, StateOffline: 4, StateOff: 4,
	} {
		if got := MachineGroup(state); got != want {
			t.Errorf("%s: group %d, want %d", state, got, want)
		}
	}
}
