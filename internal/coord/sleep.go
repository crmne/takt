package coord

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"takt.now/takt/internal/model"
	"takt.now/takt/internal/power"
	"takt.now/takt/internal/sched"
)

// Takt can put a machine to sleep and wake it with a magic packet, when the
// machine reports it can be woken (power.Info). With auto-sleep on, a machine
// that has been idle for its SleepsAfter (AutoSleepAfter unless someone set
// another time for it) with nothing queued it could run goes to sleep, and a
// queued job no awake machine can take wakes it.

const (
	// AutoSleepAfter is how long a machine with auto-sleep on stays idle
	// first, unless someone set another time for it (SetAutoSleepAfter).
	AutoSleepAfter = model.DefaultAutoSleepAfter
	// WakeTimeout is how long Wake waits for the worker to dial back in.
	WakeTimeout = 3 * time.Minute
	// rewakeAfter keeps auto-wake from sending packets every tick. Short: a
	// packet that reaches a machine still going to sleep is lost, and a job
	// then waited five minutes for the next one.
	rewakeAfter = time.Minute
	// wakeRetryAfter is how long a machine that missed its wake deadline
	// stays given up on: jobs overcommit an awake machine instead of waiting
	// for it, until a later wake gets its own deadline.
	wakeRetryAfter = 30 * time.Minute
	// wokenForHold is how long a machine Takt woke for queued jobs stays
	// awake for them while they are still queued: they may wait for its
	// first probe, its macOS image, or room the round before.
	wokenForHold = time.Hour
)

// noteConnectedLocked records that name's worker dialed in. A machine that
// was asleep, or that Takt just woke, starts its idle time afresh: the time
// it slept is not idle time, and a canary that woke it was put back to
// sleep two minutes later, before it could submit its jobs there.
func (c *Coordinator) noteConnectedLocked(name string, woke bool, now time.Time) {
	if c.connectedAt == nil {
		c.connectedAt = map[string]time.Time{}
		c.sawFresh = map[string]bool{}
	}
	c.connectedAt[name] = now
	c.sawFresh[name] = false
	if woke {
		if c.lastBusy == nil {
			c.lastBusy = map[string]time.Time{}
		}
		c.lastBusy[name] = now
	}
}

// noteWakeFailed counts a wake name didn't come back from. At
// model.MaxWakeTries in a row Takt stops waking it until it connects by
// itself, and jobs that need it say so instead of "waking" it forever.
func (c *Coordinator) noteWakeFailed(name string) {
	c.mu.Lock()
	m, ok, _ := c.store.GetMachine(name)
	if !ok || m.WontWake() || c.hub.Connected(name) {
		c.mu.Unlock()
		return
	}
	m.WakeFailures++
	err := c.store.UpdateMachine(m)
	c.mu.Unlock()
	if err == nil && m.WontWake() {
		_, _ = c.addEvent(name, WorkerEvent{Kind: "sleep", Text: fmt.Sprintf("%s %s; Takt stops trying to wake it until it connects again", name, m.WontWakeWhy())})
	}
}

// keepsAwakeLocked says why an idle machine m must not sleep yet, or "":
// it dialed in and no scheduling pass has run with its fresh probe; a
// queued job can run only there (pinned to it); or Takt woke it for a job
// that is still queued.
func (c *Coordinator) keepsAwakeLocked(m model.Machine, unplaced []model.Job, history map[string]model.HistoryStats, now time.Time) string {
	if at, ok := c.connectedAt[m.Name]; ok && !c.sawFresh[m.Name] {
		if m.Online && !m.LastProbeAt.Before(at) {
			c.sawFresh[m.Name] = true // this tick planned with it; the next may sleep it
		}
		return "it just connected"
	}
	queued := map[string]bool{}
	for _, j := range unplaced {
		queued[j.ID] = true
		for _, f := range sched.EffectiveNeeds(j, history).Features {
			if strings.HasPrefix(f, "on:") && m.HasFeature(f) {
				return "job " + j.ID + " can run only there"
			}
		}
	}
	for id, at := range c.wokeFor[m.Name] {
		if !queued[id] || now.Sub(at) >= wokenForHold {
			delete(c.wokeFor[m.Name], id) // started, placed elsewhere, gone, or held long enough
			continue
		}
		return "Takt woke it for job " + id
	}
	return ""
}

// wakeGaveUpLocked names the machines Takt has been waking for work longer
// than WakeTimeout: jobs held for them stop waiting and overcommit instead.
func (c *Coordinator) wakeGaveUpLocked(now time.Time) map[string]bool {
	out := map[string]bool{}
	for name, since := range c.wakeSince {
		if now.Sub(since) >= WakeTimeout {
			out[name] = true
		}
	}
	return out
}

// Sleep puts a machine to sleep now.
func (c *Coordinator) Sleep(name string) error {
	return c.sleepMachine(name, false)
}

func (c *Coordinator) sleepMachine(name string, automatic bool) error {
	m, ok, err := c.store.GetMachine(name)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no machine named %q", name)
	}
	if m.Coordinator {
		return errors.New("the coordinator's own machine never sleeps: every other machine needs it")
	}
	if m.Asleep() {
		return fmt.Errorf("%s is already asleep (since %s)", name, m.AsleepSince.Local().Format("15:04"))
	}
	if !m.CommandPower && m.Power != nil && m.Power.SleepsItself {
		return fmt.Errorf("%s sleeps by Windows' own timer after %d idle minutes; no program can put it to sleep on demand", name, m.Power.IdleSleepMin)
	}
	if !m.Online || !c.hub.Connected(name) {
		return fmt.Errorf("%s isn't connected, so Takt can't put it to sleep", name)
	}
	if !m.CommandPower && !m.Power.Ready() {
		return fmt.Errorf("Takt won't put %s to sleep: %s", name, m.Power.WhyNot())
	}
	if n := c.runningOn(name); n > 0 {
		return fmt.Errorf("%s is running %d job(s); it sleeps once they finish", name, n)
	}
	if m.CommandPower {
		if err := c.reservePower(name); err != nil {
			return err
		}
		defer c.releasePower(name)
	}
	if err := c.beginSleep(name, automatic); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if m.CommandPower {
		err = c.commandPower(context.Background(), name, false)
	} else {
		err = c.hub.Call(ctx, name, []string{"sleep"}, nil, nil, nil)
	}
	if err != nil {
		_ = c.setAsleepSince(name, time.Time{})
		return fmt.Errorf("%s didn't go to sleep: %v", name, err)
	}
	fmt.Fprintf(os.Stderr, "takt: put %s to sleep\n", name)
	c.triggerTick()
	return nil
}

func (c *Coordinator) beginSleep(name string, automatic bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok, err := c.store.GetMachine(name)
	if err != nil {
		return err
	}
	if !ok || m.Coordinator || m.Asleep() || !m.Online || automatic && (m.Draining() || !m.AutoSleep) {
		return fmt.Errorf("%s is no longer eligible for sleep", name)
	}
	jobs, err := c.store.ListJobsByStates(model.StateRunning)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if j.Machine == name {
			return fmt.Errorf("%s is running jobs", name)
		}
	}
	m.AsleepSince = time.Now()
	return c.store.UpdateMachine(m)
}

// setAsleepSince writes when a machine went to sleep (zero: it didn't),
// under c.mu and onto its record as it is then. A sleep waits for the
// worker's answer in between, so a drain or jobs off written meanwhile
// stays, and a machine removed meanwhile isn't written back.
func (c *Coordinator) setAsleepSince(name string, since time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok, err := c.store.GetMachine(name)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no machine named %q", name)
	}
	m.AsleepSince = since
	return c.store.UpdateMachine(m)
}

// NotAsleepAfter is how long a machine Takt put to sleep may go on
// answering before Takt decides it never slept: a sleeping machine's link
// drops within seconds.
var NotAsleepAfter = 2 * time.Minute

// stillAwake undoes the sleep of a machine whose worker still answers
// NotAsleepAfter after Takt put it to sleep, so it takes jobs again, and
// logs why with what its worker saw of the attempt.
func (c *Coordinator) stillAwake(m *model.Machine, now time.Time) {
	if !m.Asleep() || m.LidClosed || now.Sub(m.AsleepSince) < NotAsleepAfter {
		return
	}
	attempt := m.LastSleep
	if attempt != nil && attempt.At.Before(m.AsleepSince.Add(-time.Minute)) {
		attempt = nil // an older attempt's
	}
	why := attempt.Describe()
	fmt.Fprintf(os.Stderr, "takt: %s didn't go to sleep (%s)\n", m.Name, why)
	m.AsleepSince = time.Time{}
	_, _ = c.addEvent(m.Name, WorkerEvent{Kind: "sleep", Text: fmt.Sprintf("%s didn't go to sleep (%s); it takes jobs again", m.Name, why)})
}

// Wake sends a machine the magic packet and waits for its worker to dial back in.
// wakeSender picks who sends a machine's wake packet: the coordinator when
// the sleeper is on its network ("" means the coordinator), else an awake
// joined machine on the sleeper's network, since a magic packet is a LAN
// broadcast. With none there, nobody can wake it.
func wakeSender(target model.Machine, coordBroadcast string, machines []model.Machine, connected func(string) bool) (string, error) {
	if target.Power == nil || target.Power.Broadcast == "" || coordBroadcast == "" || target.Power.Broadcast == coordBroadcast {
		return "", nil
	}
	for _, m := range machines {
		if m.Name == target.Name || m.Asleep() || m.Power == nil || m.Power.Broadcast != target.Power.Broadcast {
			continue
		}
		if connected(m.Name) {
			return m.Name, nil
		}
	}
	return "", fmt.Errorf("%s is on another network (%s) and no awake machine there can send its wake packet; wake it by hand or keep one machine on that network awake", target.Name, target.Power.Broadcast)
}

func (c *Coordinator) Wake(ctx context.Context, name string) (time.Duration, error) {
	m, ok, err := c.store.GetMachine(name)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("no machine named %q", name)
	}
	if c.hub.Connected(name) && !m.Asleep() {
		return 0, nil // already awake
	}
	if m.LidClosed {
		return 0, fmt.Errorf("%s's lid is closed; it takes jobs again once someone opens it", name)
	}
	if !m.CommandPower && m.Power != nil && !m.Power.Wakeable {
		if m.Power.Fix == "" {
			return 0, fmt.Errorf("%s can't be woken over the network: %s", name, m.Power.Reason)
		}
		return 0, fmt.Errorf("%s can't be woken over the network: %s. Fix: %s", name, m.Power.Reason, m.Power.Fix)
	}
	if m.WontWake() {
		return 0, fmt.Errorf("%s %s; turn it on by hand, and Takt wakes it again once it connects", name, m.WontWakeWhy())
	}
	if !m.CommandPower && (m.Power == nil || m.Power.MAC == "") {
		return 0, fmt.Errorf("%s never reported a network address to wake it at", name)
	}
	if m.CommandPower {
		if err := c.reservePower(name); err != nil {
			return 0, err
		}
		defer c.releasePower(name)
	}
	start := time.Now()
	c.mu.Lock()
	if c.wokeAt == nil {
		c.wokeAt = map[string]time.Time{}
	}
	c.wokeAt[name] = start
	c.mu.Unlock()
	if m.CommandPower {
		if err := c.commandPower(ctx, name, true); err != nil {
			if ctx.Err() == nil {
				c.noteWakeFailed(name)
			}
			return 0, err
		}
		return c.waitForWorker(ctx, m, start, nil)
	}
	all, _ := c.store.ListMachines()
	coordBroadcast := ""
	for _, x := range all {
		if x.Coordinator && x.Power != nil {
			coordBroadcast = x.Power.Broadcast
		}
	}
	relay, err := wakeSender(m, coordBroadcast, all, c.hub.Connected)
	if err != nil {
		return 0, err
	}
	send := func() error { return power.Wake(m.Power.MAC, m.Power.Broadcast, "255.255.255.255") }
	if relay != "" {
		// A magic packet doesn't cross routers or Tailscale: a machine on
		// the sleeper's own network sends it.
		send = func() error {
			return c.hub.Call(ctx, relay, []string{"send-wake", m.Power.MAC, m.Power.Broadcast}, nil, nil, nil)
		}
		fmt.Fprintf(os.Stderr, "takt: %s sends the wake packet for %s from its network\n", relay, name)
	}
	if err := send(); err != nil {
		return 0, fmt.Errorf("sending the wake packet: %w", err)
	}
	fmt.Fprintf(os.Stderr, "takt: waking %s (%s)\n", name, m.Power.MAC)
	return c.waitForWorker(ctx, m, start, send)
}

// awake says whether a machine's worker is back. Its link alone doesn't
// tell: a machine that has just gone to sleep leaves the old one looking
// connected until a check on it fails, which can take most of a minute.
// Connecting again is what ends its sleep (linkConnected), or answering long
// after it was put to sleep (stillAwake).
func (c *Coordinator) awake(name string) bool {
	if !c.hub.Connected(name) {
		return false
	}
	m, ok, err := c.store.GetMachine(name)
	return err == nil && ok && (!m.Asleep() || m.LidClosed)
}

func (c *Coordinator) waitForWorker(ctx context.Context, m model.Machine, start time.Time, send func() error) (time.Duration, error) {
	name := m.Name
	deadline := time.Now().Add(WakeTimeout)
	resend := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if c.awake(name) {
			return time.Since(start), nil
		}
		if send != nil && time.Now().After(resend) {
			_ = send() // a packet can be lost; a sleeping machine never answers
			resend = time.Now().Add(15 * time.Second)
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	c.noteWakeFailed(name)
	if m.CommandPower {
		msg := fmt.Sprintf("%s did not connect within %s after its wake command. Check the provider console and stop unused resources to avoid charges.", name, WakeTimeout)
		_, _ = c.addEvent(name, WorkerEvent{Kind: "sleep", Text: msg})
		return 0, errors.New(msg)
	}
	if m.Off() {
		return 0, fmt.Errorf("%s didn't come back within %s after the wake packet (it was shut down: its firmware may not wake from off, so turn it on by hand)", name, WakeTimeout)
	}
	return 0, fmt.Errorf("%s didn't come back within %s after the wake packet", name, WakeTimeout)
}

// SetAutoSleep turns auto-sleep on or off for a machine and logs who asked
// ("the dashboard", "the CLI or MCP"): a machine whose sleep must stay off
// had it turned back on twice, and nothing said by what.
func (c *Coordinator) SetAutoSleep(name string, on bool, from string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok, err := c.store.GetMachine(name)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no machine named %q", name)
	}
	if on && m.Coordinator {
		return errors.New("the coordinator's own machine never sleeps")
	}
	if on && !m.CommandPower && m.Power != nil && m.Power.Virtual != "" {
		return fmt.Errorf("Takt can't auto-sleep %s: %s", name, m.Power.WhyNot())
	}
	if on && !m.CommandPower && !m.Power.Ready() {
		return fmt.Errorf("Takt can't sleep and wake %s yet: %s", name, m.Power.WhyNot())
	}
	if m.AutoSleep != on {
		state := "off"
		if on {
			state = "on"
		}
		if from == "" {
			from = "an API call"
		}
		fmt.Fprintf(os.Stderr, "takt: auto-sleep %s for %s, from %s\n", state, name, from)
	}
	m.AutoSleep = on
	return c.store.UpdateMachine(m)
}

// SetAutoSleepAfter sets how long a machine stays idle before auto-sleep
// puts it to sleep, from model.MinAutoSleepAfter to model.MaxAutoSleepAfter,
// and logs who asked, as SetAutoSleep does. 0 is Takt's own time again
// (model.DefaultAutoSleepAfter). It stays set while auto-sleep is off.
func (c *Coordinator) SetAutoSleepAfter(name string, after time.Duration, from string) error {
	m, ok, err := c.store.GetMachine(name)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no machine named %q", name)
	}
	if m.Coordinator {
		return errors.New("the coordinator's own machine never sleeps")
	}
	if !m.CommandPower && m.Power != nil && m.Power.SleepsItself {
		return fmt.Errorf("%s sleeps by its own timer, set in its system's power settings", name)
	}
	if after != 0 && (after < model.MinAutoSleepAfter || after > model.MaxAutoSleepAfter) {
		return fmt.Errorf("a machine can sleep after 1 minute to 24 hours idle, not %s", model.IdleWords(after))
	}
	sec := int(after / time.Second)
	if after == model.DefaultAutoSleepAfter {
		sec = 0
	}
	if m.AutoSleepAfterSec != sec {
		if from == "" {
			from = "an API call"
		}
		was := m.SleepsAfter()
		m.AutoSleepAfterSec = sec
		fmt.Fprintf(os.Stderr, "takt: %s sleeps after %s idle (%s before), from %s\n", name, model.IdleWords(m.SleepsAfter()), model.IdleWords(was), from)
	}
	return c.store.UpdateMachine(m)
}

func (c *Coordinator) runningOn(name string) int {
	running, _ := c.store.ListJobsByStates(model.StateRunning)
	n := 0
	for _, j := range running {
		if j.Machine == name {
			n++
		}
	}
	return n
}

// powerTick runs from each scheduling tick: it notes which machines are busy,
// wakes asleep machines that queued work needs, and puts idle auto-sleep
// machines to sleep. It never blocks the tick.
func (c *Coordinator) powerTickLocked(machines []model.Machine, running, unplaced []model.Job, history map[string]model.HistoryStats, now time.Time) {
	c.powerTickForLocked(machines, running, unplaced, history, now, nil)
}
func (c *Coordinator) powerTickForLocked(machines []model.Machine, running, unplaced []model.Job, history map[string]model.HistoryStats, now time.Time, targets map[string]string) {
	if c.lastBusy == nil {
		c.lastBusy = map[string]time.Time{}
	}
	busy := map[string]bool{}
	for _, j := range running {
		busy[j.Machine] = true
		c.lastBusy[j.Machine] = now
	}
	if c.wakeSince == nil {
		c.wakeSince = map[string]time.Time{}
	}
	for _, m := range machines {
		if _, ok := c.lastBusy[m.Name]; !ok {
			c.lastBusy[m.Name] = now // idle time counts from when the coordinator first saw it
		}
		if since, ok := c.wakeSince[m.Name]; ok && ((m.Online && !m.Asleep()) || now.Sub(since) >= wakeRetryAfter) {
			delete(c.wakeSince, m.Name) // it came back, or a later wake gets a fresh deadline
		}
	}
	// Wake: a queued job no awake machine took this tick, that an asleep one could run.
	// An auto-sleep machine that dropped off on its own (a Mac that went back
	// to sleep after a network wake) counts too: it is most likely asleep.
	// So does one that was shut down: Wake-on-LAN may turn it on if its
	// firmware allows, and after model.MaxWakeTries misses Takt stops trying.
	for _, m := range machines {
		dozed := !m.Online && m.AutoSleep && !m.WaitingForLogin()
		if !(m.Asleep() || dozed) || (!m.CommandPower && (m.Power == nil || !m.Power.Wakeable)) || m.Paused() || m.Draining() || m.WontWake() || m.LidClosed {
			continue
		}
		if t, ok := c.wokeAt[m.Name]; ok && now.Sub(t) < rewakeAfter {
			continue
		}
		if m.CommandPower && (!m.AutoSleep || c.powerBusy[m.Name] || !c.wakeSince[m.Name].IsZero()) {
			continue
		}
		awake := m
		awake.Online, awake.AsleepSince = true, time.Time{}
		for _, j := range unplaced {
			// A provider command may spend money. Wake only the specific
			// overflow worker the planner selected after trying local capacity.
			if m.CommandPower && targets[j.ID] != m.Name {
				continue
			}
			if targets[j.ID] == m.Name || sched.MachineFitsStatic(awake, j, sched.EffectiveNeeds(j, history), now) {
				name := m.Name
				if c.wokeAt == nil {
					c.wokeAt = map[string]time.Time{}
				}
				c.wokeAt[name] = now
				if _, ok := c.wakeSince[name]; !ok {
					c.wakeSince[name] = now
				}
				if c.wokeFor == nil {
					c.wokeFor = map[string]map[string]time.Time{}
				}
				if c.wokeFor[name] == nil {
					c.wokeFor[name] = map[string]time.Time{}
				}
				c.wokeFor[name][j.ID] = now
				fmt.Fprintf(os.Stderr, "takt: waking %s for queued job %s\n", name, j.ID)
				wake := c.Wake
				if c.wakeFn != nil {
					wake = c.wakeFn
				}
				go func() {
					if _, err := wake(context.Background(), name); err != nil {
						fmt.Fprintf(os.Stderr, "takt: %v\n", err)
						// Jobs held for it stop waiting now, not at the deadline.
						c.mu.Lock()
						c.wakeSince[name] = time.Now().Add(-WakeTimeout)
						c.mu.Unlock()
						c.triggerTick()
					}
				}()
				break
			}
		}
	}
	// Sleep: auto-sleep machines idle long enough with nothing queued they could run.
	// Not a draining one: someone is working on it, or it is about to leave
	// the fleet, and a sleep written after its removal would add it back.
	for _, m := range machines {
		if !m.AutoSleep || m.Draining() || m.Asleep() || !m.Online || busy[m.Name] || (!m.CommandPower && !m.Power.Ready()) || m.Coordinator {
			continue
		}
		// Jobs off means its person may be using it: it sleeps only once
		// its worker says nobody has for its SleepsAfter, and is left awake
		// where the worker can't tell.
		if m.Paused() && (m.InputIdleSec == nil || time.Duration(*m.InputIdleSec)*time.Second < m.SleepsAfter()) {
			continue
		}
		if !m.CommandPower && m.Power.SleepsItself {
			continue // one that sleeps by its own timer goes when idle, by itself
		}
		if c.keepsAwakeLocked(m, unplaced, history, now) != "" || now.Sub(c.lastBusy[m.Name]) < m.SleepsAfter() {
			continue
		}
		wanted := false
		for _, j := range unplaced {
			if sched.MachineFitsStatic(m, j, sched.EffectiveNeeds(j, history), now) {
				wanted = true
				break
			}
		}
		if wanted {
			continue
		}
		name := m.Name
		c.lastBusy[name] = now // one attempt per idle period
		sleep := func(name string) error { return c.sleepMachine(name, true) }
		if c.sleepFn != nil {
			sleep = c.sleepFn
		}
		go func() {
			if err := sleep(name); err != nil {
				fmt.Fprintf(os.Stderr, "takt: auto-sleep: %v\n", err)
			}
		}()
	}
}
