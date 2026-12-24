//go:build !windows

package worker

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/model"
)

// A Mac's Linux VM filled its disk to 0 bytes: 35 GB of build cache Takt
// kept as everyone's, base images and volumes it never counted as its own.
// In a VM Takt owns, all of it is Takt's: the build cache goes first, by
// age on every pass and down to what builds used lately under pressure,
// then images and volumes by the same rules, least recently used first.
func TestAVMTaktOwnsTidiesItsWholeDocker(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	day := 24 * time.Hour
	f := &fakeDocker{
		images: []dImage{
			{ID: "sha256:ruby", Tags: []string{"ruby:3.3"}, Created: ago(300 * day), LastTag: ago(2 * day)},
			{ID: "sha256:node", Tags: []string{"node:22"}, Created: ago(200 * day), LastTag: ago(5 * day)},
			{ID: "sha256:dangling", Created: ago(2 * day)},
			{ID: "sha256:busy", Tags: []string{"postgres:16"}, Created: ago(100 * day)},
			{ID: "sha256:pulled-now", Tags: []string{"redis:7"}, Created: ago(100 * day), LastTag: ago(time.Minute)},
		},
		containers: []dContainer{{ID: "c1", State: "running", ImageID: "sha256:busy", Volumes: []string{"pgdata"}}},
		volumes: []dVolume{
			{Name: "pgdata", Created: ago(30 * day)},
			{Name: strings.Repeat("ab", 32), Created: ago(2 * time.Hour)},
			{Name: "notes", Created: ago(20 * day)},
			{Name: "scratch", Created: ago(2 * day)},
		},
	}
	run := func(freeGB uint64) []string {
		f.removed = nil
		d := fakeDisk(freeGB*gb, 100*gb, 0)
		e := &tidyEnv{now: now, root: t.TempDir(), docker: &pruneFreer{fakeDocker: f, d: d}, cacheDisk: d, dockerDisk: d, ownedVM: true}
		runTidy(context.Background(), e.steps(), io.Discard)
		return f.removed
	}

	// With room: the volume past its age, the week-old build cache, the
	// untagged image and the anonymous volume, least recently used first,
	// and nothing else.
	got := run(50)
	want := []string{"volume notes", "build cache 168h0m0s", "image sha256:dangling", "volume " + strings.Repeat("ab", 32)}
	if !slices.Equal(got, want) {
		t.Fatalf("with room: removed %v, want %v", got, want)
	}
	// Short of 15%: the build cache by age, in step with images and
	// volumes, until back within budget (9 + 3 + 3 GB here, from a
	// pruneFreer that frees 3 GB a prune).
	got = run(9)
	if !slices.Contains(got, "build cache 168h0m0s") || !slices.Contains(got, "build cache 24h0m0s") || slices.Contains(got, "build cache 6h0m0s") {
		t.Fatalf("short: removed %v", got)
	}
	for _, kept := range []string{"image postgres:16", "image redis:7", "volume pgdata"} {
		if slices.Contains(got, kept) {
			t.Errorf("short: removed %s, which a job uses or was just pulled", kept)
		}
	}

	// On a host, Docker's build cache stays everyone's, and other images and volumes aren't Takt's.
	e := &tidyEnv{now: now, root: t.TempDir(), docker: f}
	for _, st := range e.steps() {
		if st.name == "other images" || st.name == "other volumes" {
			t.Fatalf("a host tidies %s", st.name)
		}
	}
}

// Before a job the VM checks its disk: short, it tidies first; still
// nearly full after that, it refuses the job, saying why, so the job goes
// back to the queue instead of failing halfway through its build.
func TestAVMJobWaitsForRoomOnTheVMsDisk(t *testing.T) {
	oldDisk, oldTidy := vmDockerDisk, vmTidyNow
	defer func() { vmDockerDisk, vmTidyNow = oldDisk, oldTidy }()
	free := 50 * gb
	tidied := 0
	vmDockerDisk = func(context.Context) (uint64, uint64, bool) { return free, 108 * gb, true }
	frees := uint64(0)
	vmTidyNow = func(context.Context, io.Writer) { tidied++; free += frees }

	if why := vmJobDiskRefusal(context.Background(), io.Discard); why != "" || tidied != 0 {
		t.Fatalf("room: %q, tidied %d times", why, tidied)
	}
	free, frees = 3*gb, 20*gb
	var out bytes.Buffer
	if why := vmJobDiskRefusal(context.Background(), &out); why != "" || tidied != 1 || !strings.Contains(out.String(), "tidying its disk first") {
		t.Fatalf("short, tidied back: %q, tidied %d, %q", why, tidied, out.String())
	}
	// Less than a machine keeps, but room enough in a VM.
	free, frees = 8*gb, 0
	if why := vmJobDiskRefusal(context.Background(), io.Discard); why != "" {
		t.Fatalf("7%% free: %q", why)
	}
	free, frees = 1*gb, 0
	why := vmJobDiskRefusal(context.Background(), io.Discard)
	if !strings.Contains(why, "only 1.0 GB of 108 GB free") || !strings.Contains(why, "takt status") {
		t.Fatalf("full: %q", why)
	}
}

func TestAVMTakesJobsWithLessFreeThanAMachine(t *testing.T) {
	old := ownedVM
	defer func() { ownedVM = old }()
	ownedVM = false
	if got := leastFreePercent(); got != 10 {
		t.Fatalf("a machine: %d%%", got)
	}
	ownedVM = true
	if got := leastFreePercent(); got != 5 {
		t.Fatalf("a VM: %d%%", got)
	}
}

// Tart grows a stopped VM's disk: by half, in steps of 10 GB, only while
// the Mac keeps 15% free with it.
func TestTheVMDiskGrowsWhenTheMacHasRoom(t *testing.T) {
	if got := grownDiskGB(120); got != 180 {
		t.Fatalf("120 GB grows to %d", got)
	}
	if got := planVMDiskGrowth(120, 400*gb, 1000*gb); got != 180 {
		t.Fatalf("room: %d", got)
	}
	if got := planVMDiskGrowth(120, 200*gb, 1000*gb); got != 120 {
		t.Fatalf("200 GB free less 60 is under 15%% of 1 TB: %d", got)
	}
	// What tart get printed for a Mac's Linux VM.
	tartGet := `{
  "DiskFormat" : "raw",
  "CPU" : 6,
  "State" : "running",
  "Memory" : 8192,
  "Size" : "95.400",
  "OS" : "linux",
  "MACAddress" : "32:8e:55:26:30:63",
  "Disk" : 120,
  "Display" : "1024x768",
  "Running" : true
}`
	if got := parseTartGet(tartGet); got.Disk != 120 || !got.Running {
		t.Fatalf("tart get: %+v", got)
	}
	if free, size, ok := parseDF("     Avail     1B-blocks\n3221225472 115964116992\n"); !ok || free != 3*gb || size != 108*gb {
		t.Fatalf("df: %d %d %v", free, size, ok)
	}
}

// The host keeps the VM's pass's reading of its disk, its probe reports
// it, and while it is short a note says so with how to give it room, and a
// pass starts at once (not only on the hour).
func TestTheHostReportsTheVMsDiskAndTidiesItOnPressure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TAKT_CACHE_DIR", "")
	t.Setenv("XDG_CACHE_HOME", "")
	oldTidy, oldRead := vmPressureTidy, vmDiskRead
	defer func() { vmPressureTidy, vmDiskRead = oldTidy, oldRead }()
	tidied := make(chan struct{}, 1)
	vmPressureTidy = func(context.Context) { tidied <- struct{}{} }
	vmDiskRead = func(context.Context) (uint64, uint64, error) { return 0, 0, errVMNotRunning }
	vmDiskWatch.Lock()
	vmDiskWatch.lastTidy, vmDiskWatch.lastCheck, vmDiskWatch.busy = time.Time{}, time.Time{}, false
	vmDiskWatch.Unlock()

	rep := readVMTidy("log line\n{\"freed\":{\"build caches\":1073741824},\"disk_free\":3500000000,\"disk_size\":115964116992}\n", nil, io.Discard)
	if rep.Freed[tidyVMBuildCache] != gb {
		t.Fatalf("report %+v", rep)
	}
	disks := vmDisks()
	if len(disks) != 1 || disks[0].FreePercent() != 3 || disks[0].Name != "Linux VM" {
		t.Fatalf("reported %+v", disks)
	}
	select {
	case <-tidied:
	case <-time.After(5 * time.Second):
		t.Fatal("a short VM disk started no pass")
	}
	// The card shows What, then Detail: the VM is named once ("Linux VM
	// disk 3% free", never "Linux VM disk Linux VM 3% free"). With room on
	// the Mac, Takt grows it itself and the note gives no command.
	note, ok := vmDiskNote(disks[0], vmGrowPlan{From: 120, To: 180})
	if !ok || note.What != "Linux VM disk" || !note.Info || !strings.HasPrefix(note.Detail, "3% free (3.3 GB of 108 GB)") ||
		strings.Contains(note.Detail, "Linux VM") || !strings.HasSuffix(note.Detail, "; Takt grows it from 120 GB to 180 GB once no job runs in it") || note.Fix != "" {
		t.Fatalf("note %+v", note)
	}
	// Without room, the command, after why.
	plan := vmDiskGrowPlanFor(120, 100*gb, 1000*gb, true, "/Users/me/.local/bin/tart", "")
	note, _ = vmDiskNote(disks[0], plan)
	if !strings.HasSuffix(note.Detail, "make room on the Mac, then") || note.Fix != plan.Fix || plan.Fix == "" {
		t.Fatalf("no room: %+v", note)
	}
	// While Takt grows it, the note says so, and not as Info: the dashboard
	// adds that only the jobs that need it wait.
	growing := disks[0]
	growing.GrowFromGB, growing.GrowToGB = 120, 180
	note, ok = vmDiskNote(growing, vmGrowPlan{})
	if !ok || note.Info || note.Fix != "" || !strings.HasPrefix(note.Detail, "growing from 120 GB to 180 GB") {
		t.Fatalf("growing: %+v", note)
	}
	if _, ok := vmDiskNote(model.VMDisk{Name: "Linux VM", FreeBytes: 50 * gb, SizeBytes: 108 * gb}, vmGrowPlan{}); ok {
		t.Fatal("a roomy VM disk has a note")
	}
	_ = os.Remove(vmDiskFile())
}

// The command to grow the disk by hand names Tart by its path, quoted
// (Tart lives in ~/.local/bin, which ssh's and a plain shell's PATH lack),
// runs as Takt's account on a system install, and shows only when the Mac
// hasn't the room for Takt to grow it.
func TestTheManualVMDiskFixNamesTartByItsPath(t *testing.T) {
	if p := vmDiskGrowPlanFor(120, 400*gb, 1000*gb, true, "/Users/me/.local/bin/tart", ""); p.Fix != "" || p.From != 120 || p.To != 180 {
		t.Fatalf("room: %+v", p)
	}
	p := vmDiskGrowPlanFor(120, 100*gb, 1000*gb, true, "/Users/me/My Apps/tart", "")
	want := `'/Users/me/My Apps/tart' stop takt-linux; '/Users/me/My Apps/tart' set takt-linux --disk-size 180`
	if p.Fix != want || p.To != 0 {
		t.Fatalf("no room: %+v, want %q", p, want)
	}
	p = vmDiskGrowPlanFor(120, 0, 0, false, "/var/takt/.local/bin/tart", "takt")
	want = `sudo -u takt -H '/var/takt/.local/bin/tart' stop takt-linux; sudo -u takt -H '/var/takt/.local/bin/tart' set takt-linux --disk-size 180`
	if p.Fix != want {
		t.Fatalf("system install, the Mac's disk unknown: %q, want %q", p.Fix, want)
	}
	if p := vmDiskGrowPlanFor(120, 100*gb, 1000*gb, true, "", ""); !strings.HasPrefix(p.Fix, "tart stop takt-linux; tart set") {
		t.Fatalf("no Tart found: %q", p.Fix)
	}
}

// fakeVMOps records what growing the running VM's disk does.
type fakeVMOps struct {
	calls   []string
	diskGB  int
	macFree uint64
	growing []vmDiskGrowth // what the probe saw while the VM was stopped
}

func (f *fakeVMOps) ops() linuxVMOps {
	return linuxVMOps{
		running:  func(context.Context) bool { return true },
		diskGB:   func(context.Context) int { return f.diskGB },
		hostDisk: func() (uint64, uint64, bool) { return f.macFree, 1000 * gb, true },
		stop: func(context.Context) error {
			f.calls = append(f.calls, "stop")
			for _, d := range vmDisks() {
				f.growing = append(f.growing, vmDiskGrowth{From: d.GrowFromGB, To: d.GrowToGB})
			}
			return nil
		},
		setDisk: func(_ context.Context, gb int) error {
			f.calls = append(f.calls, "set "+strconv.Itoa(gb))
			f.diskGB = gb
			return nil
		},
		boot: func(context.Context, io.Writer) error { f.calls = append(f.calls, "boot"); return nil },
		read: func(context.Context) (uint64, uint64, error) { return 0, 0, errVMNotRunning },
	}
}

// Takt grows the running VM's disk by itself when it is still short after
// a pass and the Mac has room: never while a job runs in the VM, with new
// jobs held meanwhile (the probe says it's growing), and once per reading
// taken before the growth.
func TestTaktGrowsTheRunningVMsDiskOnlyWithNoJobInIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TAKT_CACHE_DIR", t.TempDir())
	oldOps, oldEvent, oldRead := vmOps, ReportEvent, vmDiskRead
	defer func() { vmOps, ReportEvent, vmDiskRead = oldOps, oldEvent, oldRead }()
	vmDiskRead = func(context.Context) (uint64, uint64, error) { return 0, 0, errVMNotRunning }
	var events []string
	ReportEvent = func(_ context.Context, kind, text string) error { events = append(events, kind+": "+text); return nil }
	f := &fakeVMOps{diskGB: 120, macFree: 400 * gb}
	vmOps = f.ops()
	vmDiskWatch.Lock()
	vmDiskWatch.lastCheck, vmDiskWatch.lastTidy = time.Now(), time.Now() // no background reads
	vmDiskWatch.Unlock()
	saveVMDisk(15*gb, 107*gb)

	// A job runs in the VM: its marker names a live process.
	jobs := filepath.Join(linuxVMStateDir(), "jobs")
	_ = os.MkdirAll(jobs, 0o755)
	mark := filepath.Join(jobs, "job-1")
	_ = os.WriteFile(mark, []byte(strconv.Itoa(os.Getpid())), 0o644)
	var out bytes.Buffer
	growRunningLinuxVMDisk(context.Background(), &out)
	if len(f.calls) != 0 || !strings.Contains(out.String(), "once no job runs in it") {
		t.Fatalf("with a job in the VM: %v, %q", f.calls, out.String())
	}
	// A marker whose process is gone is no job.
	_ = os.WriteFile(mark, []byte("0"), 0o644)

	// The Mac without room: nothing, and the note gives the command.
	f.macFree = 100 * gb
	growRunningLinuxVMDisk(context.Background(), io.Discard)
	if len(f.calls) != 0 {
		t.Fatalf("without room on the Mac: %v", f.calls)
	}

	f.macFree = 400 * gb
	out.Reset()
	growRunningLinuxVMDisk(context.Background(), &out)
	if want := []string{"stop", "set 180", "boot"}; !slices.Equal(f.calls, want) {
		t.Fatalf("grew with %v, want %v", f.calls, want)
	}
	if len(f.growing) != 1 || f.growing[0].From != 120 || f.growing[0].To != 180 {
		t.Fatalf("the probe while the VM was stopped: %+v", f.growing)
	}
	if !strings.Contains(out.String(), "grew the Linux VM's disk from 120 GB to 180 GB") ||
		len(events) != 1 || !strings.HasPrefix(events[0], "disk: grew the Linux VM's disk on ") || !strings.HasSuffix(events[0], " from 120 GB to 180 GB") {
		t.Fatalf("said %q, events %v", out.String(), events)
	}
	if d := vmDisks(); len(d) != 1 || d[0].GrowToGB != 0 {
		t.Fatalf("after growing: %+v", d)
	}
	// The reading is from before the growth (the VM couldn't be read
	// after): it doesn't grow again on it, at the next pass or start.
	f.calls = nil
	growRunningLinuxVMDisk(context.Background(), io.Discard)
	growLinuxVMDisk(context.Background(), io.Discard)
	if len(f.calls) != 0 {
		t.Fatalf("grew again on the old reading: %v", f.calls)
	}
	_ = os.Remove(vmDiskFile())
}
