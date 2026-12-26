package sched

import (
	"fmt"
	"time"

	"takt.now/takt/internal/model"
)

// ShedMemPSI is the memory pressure (Linux PSI some avg10, outside Takt's
// jobs) at which a machine is short of memory for what already runs on
// it: its sessions and apps are waiting on reclaim and swap. It is above
// MaxMemPSI, where Takt only stops starting jobs there.
const ShedMemPSI = 25.0

// ShedCooldown is how long Takt waits after sending a job back to the
// queue to free memory on a machine before it sends another from there:
// long enough for the memory to come back and the pressure to show it.
const ShedCooldown = 30 * time.Second

// ShortOfMemory says why Linux machine m, as its worker last reported it,
// has too little memory for what runs on it, or "" when it has enough:
// less available than the headroom Takt keeps for the system, or memory
// pressure outside Takt's jobs at ShedMemPSI or more. Other systems report
// no such figures, and a machine whose worker isn't heard from is left
// alone.
func ShortOfMemory(m model.Machine) string {
	if m.OS != "linux" || !m.Online || m.MemTotalMB <= 0 {
		return ""
	}
	if h := memHeadroomMB(m); m.MemAvailMB > 0 && m.MemAvailMB < h {
		return fmt.Sprintf("%s memory free, less than the %s kept for the system", fmtGB(m.MemAvailMB), fmtGB(h))
	}
	if m.MemPSI >= ShedMemPSI {
		return fmt.Sprintf("memory pressure %.0f%% outside its jobs", m.MemPSI)
	}
	// Its jobs are at the ceiling on what they may use together and wait
	// for memory there: a job stalled at its own cap, below the ceiling, is
	// its own business and sending another back would give it nothing.
	if m.JobsBudgetMB > 0 && m.JobsUseMB >= m.JobsBudgetMB*95/100 && m.MemPSIJobs >= ShedMemPSI {
		return fmt.Sprintf("its jobs use %s of the %s they may use together, memory pressure %.0f%% among them", fmtGB(m.JobsUseMB), fmtGB(m.JobsBudgetMB), m.MemPSIJobs)
	}
	return ""
}

// ShedVictim picks the job running on machine to send back to the queue
// when that machine is short of memory: the lowest priority class first,
// and in it the one that started last, which loses the least work. Jobs
// already going back (skip) and jobs attached to another are left out, and a
// preview goes only when nothing else is left: it holds little, and someone
// is looking at it. It returns false when nothing runs there to send.
func ShedVictim(machine string, running []model.Job, skip map[string]string) (model.Job, bool) {
	var victim model.Job
	found := false
	for _, j := range running {
		if j.Machine != machine || j.AttachedTo != "" {
			continue
		}
		if _, going := skip[j.ID]; going {
			continue
		}
		sooner := j.Priority < victim.Priority || j.Priority == victim.Priority && j.StartedAt.After(victim.StartedAt)
		if j.Preview != victim.Preview {
			sooner = victim.Preview
		}
		if !found || sooner {
			victim, found = j, true
		}
	}
	return victim, found
}
