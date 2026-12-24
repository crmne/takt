package worker

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The kernel can kill some of a job's processes at its memory cap and
// leave the rest running: a test runner loses two workers, a browser loses
// a renderer, and the job goes on to fail as if its code were wrong (or
// even passes). Only the main process dying showed as a cap hit, so Takt
// neither said so nor retried with more memory. The job's cgroup counts
// every such kill in memory.events; oomWatch follows that count while the
// job runs, says so in its log as it happens, and settleOOMKills decides
// what the count means for the job's result.

// oomPollInterval is how often a running job's memory.events is read.
// A cgroup is removed as soon as its last process exits, so this is also
// how late a kill just before the end can be seen. It is short: the first
// kill stops the whole job (watchMemCap's kill), and until then the kernel
// may go on killing its processes one at a time, hundreds a second when a
// browser suite fills its cap.
var oomPollInterval = 100 * time.Millisecond

// readOOMKills is how many processes in the cgroup at dir the kernel has
// killed at a memory limit, from its memory.events (0 when unreadable).
func readOOMKills(dir string) int {
	if dir == "" {
		return 0
	}
	data, err := os.ReadFile(filepath.Join(dir, "memory.events"))
	if err != nil {
		return 0
	}
	kills := 0
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && (fields[0] == "oom_kill" || fields[0] == "oom_group_kill") {
			if n, err := strconv.Atoi(fields[1]); err == nil && n > kills {
				kills = n
			}
		}
	}
	return kills
}

// containerKills counts the OOM kills in the slice of a --here job's
// containers that happened at the job's cap. A container the job gave a
// smaller memory limit (docker run --memory) is killed at that limit, with
// room left in the job's: that is the job's own business, as it is without
// Takt, and more memory for the job wouldn't change it. The slice counts
// both, and keeps the count when a container is gone.
type containerKills struct {
	memMB int
	small map[string]int // kills seen in each container with a smaller limit
	gone  map[string]int // looks since such a container was last there
	other int            // kills in small containers no longer readable
}

func (c *containerKills) read(slice string) int {
	total := readOOMKills(slice) // before its containers', which only grow
	entries, err := os.ReadDir(slice)
	if err != nil {
		return max(total-c.excused(), 0)
	}
	if c.small == nil {
		c.small, c.gone = map[string]int{}, map[string]int{}
	}
	here := map[string]bool{}
	capped := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(slice, e.Name())
		kills := readOOMKills(dir)
		if limit, ok := cgroupLimitBytes(dir); ok && limit < int64(c.memMB)<<20 {
			c.small[e.Name()] = kills
		}
		if _, ok := c.small[e.Name()]; ok {
			here[e.Name()] = true
			c.small[e.Name()] = max(c.small[e.Name()], kills)
		} else {
			capped += kills
		}
	}
	// A small container that was killed and went between two looks left its
	// kill in the slice's count alone.
	justGone := false
	for name := range c.small {
		if here[name] {
			delete(c.gone, name)
			continue
		}
		c.gone[name]++
		justGone = justGone || c.gone[name] <= 2
	}
	if left := total - c.excused() - capped; justGone && left > 0 {
		c.other += left
	}
	return max(total-c.excused(), 0)
}

// excused is how many kills seen so far weren't at the job's cap.
func (c *containerKills) excused() int {
	n := c.other
	for _, k := range c.small {
		n += k
	}
	return n
}

// cgroupLimitBytes is the memory limit of the cgroup at dir, if it has one.
func cgroupLimitBytes(dir string) (int64, bool) {
	b, err := os.ReadFile(filepath.Join(dir, "memory.max"))
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64) // or "max"
	return n, err == nil
}

// oomKillsSentence says how many processes were killed at the cap, for
// the job's log: "2 processes in this job were killed at its memory cap (4G)".
func oomKillsSentence(kills, memMB int) string {
	what := fmt.Sprintf("%d processes in this job were", kills)
	if kills == 1 {
		what = "1 process in this job was"
	}
	if memMB <= 0 {
		return what + " killed at its memory cap"
	}
	return fmt.Sprintf("%s killed at its memory cap (%s)", what, formatMemCap(memMB))
}

// oomWatch follows a running job's OOM kill count and writes a line to its
// log each time it grows.
type oomWatch struct {
	mu    sync.Mutex
	kills int
	memMB int
	out   io.Writer
	done  chan struct{}
	wg    sync.WaitGroup
	stall *capStall
	read  func(dir string) int
	kill  func() // stops the whole job at its first kill (nil: none)
	fired bool
}

// watchOOMKills reads the count from the cgroup dir() names, every
// oomPollInterval until stop. dir may return "" until the cgroup exists.
func watchOOMKills(dir func() string, memMB int, out io.Writer) *oomWatch {
	return watchMemCap(dir, memMB, out, nil, nil)
}

// watchMemCap is watchOOMKills that also watches for the job being stuck
// at its cap (stall; nil for none) and stops it when it is. While it
// runs, the job's cgroup counts as a job's in the machine's pressure.
//
// kill, when not nil, stops the whole job as soon as the kernel kills one
// of its processes at the cap. The kernel kills one process at a time and
// the job's runner starts new ones (a browser its renderers, a test runner
// its workers), so a job left running at its cap had hundreds killed in
// seconds, the machine's load climbing with them. A job missing a process
// can't be trusted to pass anyway: it ends as a cap hit, retried with more
// memory. Where the cgroup itself kills the whole group at once
// (memory.oom.group), kill only makes sure.
func watchMemCap(dir func() string, memMB int, out io.Writer, stall *capStall, kill func()) *oomWatch {
	return watchKills(dir, readOOMKills, memMB, out, stall, kill)
}

// watchKills is watchMemCap with the kills counted by read.
func watchKills(dir func() string, read func(string) int, memMB int, out io.Writer, stall *capStall, kill func()) *oomWatch {
	w := &oomWatch{memMB: memMB, out: out, done: make(chan struct{}), stall: stall, read: read, kill: kill}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		t := time.NewTicker(oomPollInterval)
		defer t.Stop()
		cg := ""
		defer func() { dropRunningJobCgroup(cg) }()
		for {
			select {
			case <-w.done:
				return
			case now := <-t.C:
				if cg == "" {
					if cg = dir(); cg == "" {
						continue
					}
					jobID := ""
					if stall != nil {
						jobID = stall.jobID
					}
					addRunningJobCgroupFor(cg, jobID)
				}
				w.observe(w.read(cg))
				if stall.check(cg, now) {
					stall.found(w.out)
				}
			}
		}
	}()
	return w
}

// stuck says whether the job was stopped stuck at its cap; read it after stop.
func (w *oomWatch) stuck() bool {
	return w.stall != nil && w.stall.stuck
}

// observe records a count read from memory.events, and stops the job at
// the first kill. It writes nothing to the job's log: a count that grew
// line by line ("1 process", "3 processes", "4 processes") read as several
// failures, so the job's result says it in one line once it has ended
// (the coordinator's "stopped at its 3G memory cap; retrying with 4.5G").
func (w *oomWatch) observe(kills int) {
	w.mu.Lock()
	if kills <= w.kills {
		w.mu.Unlock()
		return
	}
	w.kills = kills
	var kill func()
	if w.kill != nil && !w.fired {
		w.fired = true
		kill = w.kill
	}
	w.mu.Unlock()
	if kill != nil {
		kill()
	}
}

// stop ends the watch, takes a last reading (the cgroup may already be
// gone; then the count stands as last read), and returns the count. The
// job has ended by then: nothing is left to stop.
func (w *oomWatch) stop(last int) int {
	close(w.done)
	w.wg.Wait()
	w.mu.Lock()
	w.kill = nil
	w.mu.Unlock()
	w.observe(last)
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.kills
}

// settleOOMKills applies a job's OOM kill count to its result. A job that
// failed with processes killed at its cap failed because of the cap,
// timed out included (a runner waits on a worker that is gone): it ends
// as a cap hit, which the coordinator retries once with more memory. A job
// that passed anyway stays passed; the coordinator records its run as at
// the cap, so the next one gets more.
func settleOOMKills(res *ExecResult, kills, memMB int, out io.Writer) {
	if kills <= 0 || memMB <= 0 {
		return
	}
	res.OOMKills = kills
	if strings.HasPrefix(res.FailReason, "killed: memory cap ") {
		return
	}
	if res.ExitCode == 0 && res.InfraError == "" {
		if out != nil {
			fmt.Fprintf(out, "\ntakt: the job passed, but %s; its next run gets more memory\n", oomKillsSentence(kills, memMB))
		}
		return
	}
	res.ExitCode = 137
	res.InfraError = ""
	if res.PeakMemMB < memMB {
		res.PeakMemMB = memMB // the kernel only kills at the cap
	}
	res.FailReason = capReason(memMB, "")
}

// capReason is the FailReason of a job stopped at its memory cap of memMB,
// with what else there is to say of it (none when ""). The coordinator
// knows a cap hit by it, and says it as CapStopped words it.
func capReason(memMB int, detail string) string {
	r := fmt.Sprintf("killed: memory cap %s reached", formatMemCap(memMB))
	if detail != "" {
		r += " (" + detail + ")"
	}
	return r
}

// IsCapHit says whether a job's FailReason is a cap hit (capReason).
func IsCapHit(reason string) bool { return strings.HasPrefix(reason, "killed: memory cap ") }

// CapStopped words a cap hit's FailReason for people: "killed: memory cap
// 3G reached (stuck at it)" is "stopped at its 3G memory cap (stuck at
// it)". Anything else comes back as it is.
func CapStopped(reason string) string {
	rest, ok := strings.CutPrefix(reason, "killed: memory cap ")
	if !ok {
		return reason
	}
	size, detail, _ := strings.Cut(rest, " reached")
	return "stopped at its " + size + " memory cap" + detail
}

// shareWriter makes out safe for the OOM watch to write to beside the
// job's own output. A file stays as it is: a child writes to it directly
// (no pipe for Wait to drain), and each write lands whole.
func shareWriter(out io.Writer) io.Writer {
	switch out.(type) {
	case nil, *os.File, *lockedWriter:
		return out
	}
	return &lockedWriter{w: out}
}
