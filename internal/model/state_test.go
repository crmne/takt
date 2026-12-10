package model

import (
	"testing"
	"time"
)

func TestMachineStates(t *testing.T) {
	now := time.Now()
	cases := []struct {
		m    Machine
		want string
	}{
		{Machine{Online: true}, StateReady},
		{Machine{Online: true, Readiness: []ReadyItem{{What: "macOS Xcode image", Detail: "downloading 3%"}}}, StateReady}, // not blocking
		{Machine{Online: true, Readiness: []ReadyItem{{What: "macOS image", Detail: "downloading 45%", Blocking: true}}}, StateGettingReady},
		{Machine{Online: true, Readiness: []ReadyItem{{What: "macOS image", Blocking: true}, {What: "Docker", Fix: "sudo systemctl enable --now docker", Blocking: true}}}, StateNeedsSetup},
		{Machine{AsleepSince: now}, StateAsleep},
		// A FileVault Mac that shut down may wait at its login instead, which
		// Takt can't tell from off: off too.
		{Machine{FileVault: true, ShutDownAt: now}, StateOff},
		{Machine{FileVault: true, SystemService: true, ShutDownAt: now}, StateOff},
		// Its worker said the system was shutting down: off, not asleep.
		{Machine{ShutDownAt: now}, StateOff},
		{Machine{ShutDownAt: now, AutoSleep: true}, StateOff},
		{Machine{Online: true, ShutDownAt: now}, StateReady}, // back: never off while online
		{Machine{}, StateOffline},
		{Machine{Online: true, PausedSince: now}, StateMachineStopped},
		{Machine{PausedSince: now}, StateOffline}, // offline says more than paused
	}
	for i, c := range cases {
		if got := c.m.MachineState(); got != c.want {
			t.Errorf("case %d: got %q want %q", i, got, c.want)
		}
	}
}
