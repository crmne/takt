package coord

import (
	"context"
	"fmt"
	"os"
	"time"

	"takt.now/takt/internal/model"
)

// Stopping a machine ("stop using", called pause before) is for a machine
// someone wants to themselves for a while: a laptop on the move, a Mac in
// use for a demo. It stays joined and keeps reporting its stats, but Takt
// runs nothing there, and neither puts it to sleep nor wakes it. The jobs it
// was running are stopped there for real and go back to the queue, as if
// just submitted, so another machine with room takes them; jobs only it can
// run wait until someone uses it again. In code and in the store the state
// is still "paused" (PausedSince), so a stop outlasts upgrades.

// resolveMachine finds a machine by its name in Takt.
func (c *Coordinator) resolveMachine(name string) (model.Machine, error) {
	if m, ok, err := c.store.GetMachine(name); err != nil || ok {
		return m, err
	}
	return model.Machine{}, fmt.Errorf("no machine named %q", name)
}

// selfName is the coordinator's own machine, or "" before its worker joined.
func (c *Coordinator) selfName() string {
	ms, _ := c.store.ListMachines()
	for _, m := range ms {
		if m.Coordinator {
			return m.Name
		}
	}
	return ""
}

// StopUsing stops using a machine (on), or uses it again. Stopping sends
// every job running there back to the queue; stopping a stopped machine
// keeps the time it was first stopped.
func (c *Coordinator) StopUsing(name string, on bool) (PauseResult, error) {
	m, err := c.resolveMachine(name)
	if err != nil {
		return PauseResult{}, err
	}
	switch {
	case on && !m.Paused():
		m.PausedSince = time.Now()
		m.DrainingSince = time.Time{}
		m.DrainRemove = false
		fmt.Fprintf(os.Stderr, "takt: jobs off on %s\n", m.Name)
	case !on && (m.Paused() || m.Draining()):
		m.PausedSince = time.Time{}
		m.DrainingSince = time.Time{}
		m.DrainRemove = false
		fmt.Fprintf(os.Stderr, "takt: jobs on for %s again\n", m.Name)
	default:
		return PauseResult{Machine: m}, nil
	}
	if err := c.store.UpsertMachine(m); err != nil {
		return PauseResult{}, err
	}
	res := PauseResult{Machine: m}
	if on {
		res.Requeued = c.requeueFrom(m, machineLabelFor(m)+" was stopped, so this job went back to the queue", RequeueStopWait)
	}
	c.triggerTick()
	return res, nil
}

// requeueFrom sends every job running on m back to the queue, with note in
// each one's log, and returns how many it sent.
func (c *Coordinator) requeueFrom(m model.Machine, note string, stopWait time.Duration) int {
	running, err := c.store.ListJobsByStates(model.StateRunning)
	if err != nil {
		return 0
	}
	n := 0
	for _, j := range running {
		if j.Machine == m.Name && j.AttachedTo == "" && c.requeue(j.ID, m, note, stopWait) {
			n++
		}
	}
	return n
}

// RequeueStopWait bounds how long a job sent back to the queue waits for
// its last run to end before it may start again elsewhere.
var RequeueStopWait = 2 * time.Minute

// requeue puts a job running on stopped machine m back in the queue as if
// just submitted: same id, priority, sizing, group and dedupe key, and no
// failure or retry counted, with note (also written to its log) as its
// reason. It starts a new attempt, so the new run never
// shares a scope, container or worker log with the old one, and it is held
// until the old run is stopped on m and its goroutine has returned, so the
// two never write the job's log or state at once, for up to stopWait (a
// machine going to sleep may never answer).
func (c *Coordinator) requeue(jobID string, m model.Machine, note string, stopWait time.Duration) bool {
	c.mu.Lock()
	j, ok, _ := c.store.GetJob(jobID)
	if !ok || j.State != model.StateRunning || j.Machine != m.Name {
		c.mu.Unlock()
		return false
	}
	old := j
	backToQueue(&j)
	j.Reason = note
	c.requeueing[j.ID] = "going back to the queue: Takt is stopping it on " + m.Name
	if err := c.store.SaveJob(j); err != nil {
		delete(c.requeueing, j.ID)
		c.mu.Unlock()
		return false
	}
	if cancel, ok := c.cancels[j.ID]; ok {
		cancel()
		delete(c.cancels, j.ID)
	}
	done := c.runDone[runKey(old)]
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), stopWait)
		defer cancel()
		c.stopAttemptOn(ctx, m, old)
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				fmt.Fprintf(os.Stderr, "takt: job %s's last run on %s didn't end in %s; starting it again anyway\n", j.ID, m.Name, stopWait)
			}
		}
		if f, err := os.OpenFile(j.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			_, _ = fmt.Fprintf(f, "\ntakt: %s\n", note)
			_ = f.Close()
		}
		_ = os.Remove(attachOffsetPath(j.LogPath))
		c.mu.Lock()
		delete(c.requeueing, j.ID)
		c.mu.Unlock()
		c.triggerTick()
	}()
	return true
}

// backToQueue makes a running job queued again as if just submitted, on a
// new attempt, with no failure or retry counted.
func backToQueue(j *model.Job) {
	j.State = model.StateQueued
	j.Machine, j.VM, j.PlaceNote = "", "", ""
	j.Requeues++
	j.StartedAt = time.Time{}
	j.Reason = ""
	if j.AskedCores > 0 {
		j.Needs.Cores, j.AskedCores = j.AskedCores, 0
	}
	j.MemClampMB, j.ClampNote = 0, ""
	j.ReservedMemMB, j.ReservedCores = 0, 0
}

// stopAttemptOn stops a job's run on m for real (its scope, container or
// VM), as cancelling it does, and waits for the worker to answer.
func (c *Coordinator) stopAttemptOn(ctx context.Context, m model.Machine, j model.Job) {
	if c.stopFn != nil {
		c.stopFn(m, j.ID)
		return
	}
	if err := c.remoteFor(m).StopJob(ctx, j.ID); err != nil {
		// The reaper stops it once the worker answers: the job no longer
		// runs on m, so nothing keeps its attempt there.
		fmt.Fprintf(os.Stderr, "takt: stopping job %s on %s: %v\n", j.ID, m.Name, err)
	}
}

// machineLabelFor names a machine for people.
func machineLabelFor(m model.Machine) string { return m.Name }

func runKey(j model.Job) string { return fmt.Sprintf("%s#%d", j.ID, j.Attempt()) }

// trackRun notes that a goroutine runs this attempt of j; the function it
// returns marks it done. A second call for the same attempt (runJob, then
// attachAndFinish) leaves the first in charge.
func (c *Coordinator) trackRun(j model.Job) func() {
	key := runKey(j)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.runDone[key]; ok {
		return func() {}
	}
	ch := make(chan struct{})
	c.runDone[key] = ch
	return func() {
		c.mu.Lock()
		if c.runDone[key] == ch {
			delete(c.runDone, key)
		}
		if j.Machine != "" {
			if c.lastBusy == nil {
				c.lastBusy = map[string]time.Time{}
			}
			c.lastBusy[j.Machine] = time.Now()
		}
		c.mu.Unlock()
		close(ch)
	}
}

// keepCoordinatorFields copies onto a freshly probed machine record what
// the coordinator decides and a probe can't know: whether Takt put it to
// sleep, its auto-sleep, Interactive and capability settings and whether someone stopped using it.
func keepCoordinatorFields(updated *model.Machine, cur model.Machine) {
	updated.AsleepSince, updated.AutoSleep, updated.PausedSince = cur.AsleepSince, cur.AutoSleep, cur.PausedSince
	updated.DrainingSince, updated.DrainRemove, updated.Ephemeral = cur.DrainingSince, cur.DrainRemove, cur.Ephemeral
	updated.Interactive, updated.InteractiveApplied = cur.Interactive, cur.InteractiveApplied
	updated.WindowsVMs, updated.MacOSVMs, updated.LinuxVM = cur.WindowsVMs, cur.MacOSVMs, cur.LinuxVM
	// A Windows job's own worker says nothing of its job in its probe: lose
	// this and it shows up as a machine of its own and gets settings.
	updated.EphemeralJob = cur.EphemeralJob
	updated.Coordinator = cur.Coordinator
	updated.VMsByDefault = cur.VMsByDefault
}

// PauseResult is what stop-using and use-again answer: the machine, and how
// many of its running jobs went back to the queue.
type PauseResult struct {
	Machine  model.Machine `json:"machine"`
	Requeued int           `json:"requeued"`
}

// DrainMachineResult is what draining or un-draining one machine answers.
type DrainMachineResult struct {
	Machine model.Machine `json:"machine"`
	Running int           `json:"running"`
	Removed bool          `json:"removed,omitempty"`
}

// EphemeralOfflineRemove is how long an ephemeral machine stays in the fleet
// after going offline before the coordinator removes it automatically. It
// matches LinkReattachWait so brief network blips still reconnect cleanly.
var EphemeralOfflineRemove = 2 * time.Minute

// DrainMachine stops new placements on one machine while letting its running
// jobs finish (on), or lets it take jobs again (!on). With remove, the
// machine is removed from the fleet once no jobs remain on it (immediately if
// it is already idle).
func (c *Coordinator) DrainMachine(name string, on, remove bool) (DrainMachineResult, error) {
	c.mu.Lock()
	m, err := c.resolveMachine(name)
	if err != nil {
		c.mu.Unlock()
		return DrainMachineResult{}, err
	}
	if on && remove && m.Coordinator {
		c.mu.Unlock()
		return DrainMachineResult{}, fmt.Errorf("can't remove the coordinator's own machine %q", m.Name)
	}
	changed := false
	if on {
		if !m.Draining() {
			m.DrainingSince = time.Now()
			changed = true
		}
		if remove && !m.DrainRemove {
			m.DrainRemove = true
			changed = true
		}
	} else if m.Draining() || m.DrainRemove {
		m.DrainingSince = time.Time{}
		m.DrainRemove = false
		changed = true
	}
	if changed {
		if err := c.store.UpsertMachine(m); err != nil {
			c.mu.Unlock()
			return DrainMachineResult{}, err
		}
		if on {
			if m.DrainRemove {
				fmt.Fprintf(os.Stderr, "takt: draining %s (will remove when idle)\n", m.Name)
			} else {
				fmt.Fprintf(os.Stderr, "takt: draining %s\n", m.Name)
			}
		} else if m.Paused() {
			fmt.Fprintf(os.Stderr, "takt: drain cancelled on %s; jobs are still off on it\n", m.Name)
		} else {
			fmt.Fprintf(os.Stderr, "takt: drain cancelled on %s; it takes jobs again\n", m.Name)
		}
	}
	running := 0
	if jobs, err := c.store.ListJobsByStates(model.StateRunning); err == nil {
		for _, j := range jobs {
			if j.Machine == m.Name && j.AttachedTo == "" {
				running++
			}
		}
	}
	if on && m.DrainRemove && running == 0 {
		if err := c.removeIdleMachineLocked(m.Name); err != nil {
			c.mu.Unlock()
			return DrainMachineResult{}, err
		}
		c.mu.Unlock()
		c.finishMachineRemoval(m.Name)
		return DrainMachineResult{Machine: m, Running: 0, Removed: true}, nil
	}
	c.mu.Unlock()
	if changed {
		c.triggerTick()
	}
	return DrainMachineResult{Machine: m, Running: running}, nil
}

// removeIdleMachineLocked revokes name's tokens and deletes its machine row
// while c.mu is held. Callers must verify that no jobs are running on name
// under c.mu, then call finishMachineRemoval(name) after releasing c.mu.
func (c *Coordinator) removeIdleMachineLocked(name string) error {
	c.tokens.revoke(name)
	return c.store.DeleteMachine(name)
}

// finishMachineRemoval drops any live link, schedules tunnel cleanup and wakes
// the scheduler after removeIdleMachineLocked has released c.mu.
func (c *Coordinator) finishMachineRemoval(name string) {
	c.hub.Drop(name)
	c.RemoveTunnel(name, tunnelLinger)
	c.triggerTick()
}

type machineRemoval struct {
	name string
	why  string
}

// retireMachinesLocked atomically removes machines eligible for automatic
// retirement while c.mu is held (preventing a concurrent drain cancel or
// reconnect from racing with removal): machines drained with --remove that
// have no running jobs left, and ephemeral machines offline past
// EphemeralOfflineRemove. Callers must call finishMachineRemoval for each
// returned entry after releasing c.mu.
func (c *Coordinator) retireMachinesLocked(machines []model.Machine, running []model.Job, now time.Time) []machineRemoval {
	busy := map[string]bool{}
	for _, j := range running {
		if j.Machine != "" {
			busy[j.Machine] = true
		}
	}
	var out []machineRemoval
	for _, m := range machines {
		if m.Coordinator || m.EphemeralJob != "" || busy[m.Name] {
			continue
		}
		why := ""
		switch {
		case m.Draining() && m.DrainRemove:
			why = "finished draining"
		case m.Ephemeral && !m.Online && !m.OfflineSince.IsZero() && now.Sub(m.OfflineSince) >= EphemeralOfflineRemove:
			why = "is ephemeral and stayed offline past the reconnect window"
		default:
			continue
		}
		if err := c.removeIdleMachineLocked(m.Name); err != nil {
			fmt.Fprintf(os.Stderr, "takt: removing %s (%s): %v\n", m.Name, why, err)
			continue
		}
		out = append(out, machineRemoval{name: m.Name, why: why})
	}
	return out
}
