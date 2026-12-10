package sched

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"takt.now/takt/internal/model"
	"takt.now/takt/internal/paths"
)

// Whether a job fits a machine is decided in one place: refuseStatic for
// what holds whatever runs there (it is online, has the features, is big
// enough), refuseNow for room at the moment. Placement asks whether they
// refuse; the wait reason words their refusal. So the two can't drift.

// Refusal is why a job can't start on a machine right now, in parts the
// dashboard and the wait reason compose: State is what the machine is like
// ("0 of 24 cores free"), Need what the job asks of it ("6"), and Busy says
// the machine only lacks room at the moment, so it can take the job later.
// The zero Refusal means the job fits.
type Refusal struct {
	State string
	Need  string
	Busy  bool
}

// String words the refusal on its own: "0 of 24 cores free, needs 6".
func (r Refusal) String() string {
	if r.Need == "" {
		return r.State
	}
	return r.State + ", needs " + r.Need
}

// Usage is what the jobs placed on a machine hold there.
type Usage struct {
	Cores    int
	MemMB    int
	VMMemMB  int // held by container jobs in the machine's Docker VM (macOS)
	GPUMemMB int
	Jobs     int
	MacJobs  int // jobs in macOS VMs (Apple allows two)
	WinJobs  int // jobs in Windows VMs
	// fresh are cores placed in this planning round, after the machine's
	// last CPU reading, so that reading doesn't show them yet.
	fresh int
}

// add is u with j placed on m, holding n with cores of its cores.
func (u Usage) add(m model.Machine, j model.Job, n model.Needs, cores int) Usage {
	u.Cores += cores
	u.MemMB += n.MemMB
	if InDockerVM(m, j) {
		u.VMMemMB += n.MemMB
	}
	u.GPUMemMB += n.GPUMemMB
	u.Jobs++
	if m.OS == "darwin" && isMacVMJob(j) {
		u.MacJobs++
	}
	if InWindowsVM(m, j) {
		u.WinJobs++
	}
	return u
}

// UsageOf is what the running jobs hold on each machine, sized as
// placement sizes them.
func UsageOf(machines []model.Machine, running []model.Job, history map[string]model.HistoryStats) map[string]Usage {
	byName := make(map[string]model.Machine, len(machines))
	for _, m := range machines {
		byName[m.Name] = m
	}
	used := make(map[string]Usage, len(machines))
	for _, r := range running {
		if r.State != model.StateRunning || r.AttachedTo != "" {
			continue // an attached job shares another's run and reserves nothing
		}
		n := EffectiveNeeds(r, history)
		used[r.Machine] = used[r.Machine].add(byName[r.Machine], r, n, n.Cores)
	}
	return used
}

// Refuse says why j can't start on m now, or the zero Refusal when it can.
// Its cores are judged as placement's elastic grant judges them: half of
// what it asked is enough to start.
func Refuse(m model.Machine, u Usage, j model.Job, n model.Needs, now time.Time) Refusal {
	if r := refuseStatic(m, j, n, now); r != (Refusal{}) {
		return r
	}
	n.Cores = minGrant(n.Cores)
	return refuseNow(m, u, j, n)
}

// UnsealedFor says why a job with secrets can't run on machine name, which
// holds no box of them: the submitter sealed them before it joined.
func UnsealedFor(name string) string {
	return unsealedPrefix + name + " joined; resubmit to use it"
}

const unsealedPrefix = "its secrets were sealed before "

// IsUnsealed says whether a refusal's state is UnsealedFor's.
func IsUnsealed(state string) bool { return strings.HasPrefix(state, unsealedPrefix) }

// MachineFitsStatic says whether j could ever run on m as it is: what
// doesn't depend on the jobs running there.
func MachineFitsStatic(m model.Machine, j model.Job, n model.Needs, now time.Time) bool {
	return refuseStatic(m, j, n, now) == Refusal{}
}

// MachineFitsNow says whether j, with n.Cores cores, starts on m now.
func MachineFitsNow(m model.Machine, u Usage, j model.Job, n model.Needs, now time.Time) bool {
	return refuseStatic(m, j, n, now) == Refusal{} && refuseNow(m, u, j, n) == Refusal{}
}

// minGrant is the fewest cores an elastic grant gives a job that asked for
// cores: half, and at least one.
func minGrant(cores int) int {
	return max((cores+1)/2, 1)
}

// refuseStatic judges cores by the elastic grant: a machine with half of
// what the job asks can still run it.
func refuseStatic(m model.Machine, j model.Job, n model.Needs, now time.Time) Refusal {
	// Its secrets open only with the keys they were sealed to: a machine
	// that holds no box of them can't run it, however idle (and is never
	// woken for it).
	if j.SealedFor != nil && !slices.Contains(j.SealedFor, m.Name) && m.EphemeralJob == "" {
		return Refusal{State: UnsealedFor(m.Name)}
	}
	switch {
	case StoppedFor(m, j):
		return Refusal{State: "jobs off since " + SinceClock(m.PausedSince, now) + "; it runs jobs once someone turns Run jobs here on"}
	case m.Draining():
		return Refusal{State: "draining since " + SinceClock(m.DrainingSince, now) + "; it takes no new jobs while running ones finish"}
	case m.EphemeralJob != "":
		return Refusal{State: "a Windows job's own VM"} // it runs that job only, never one placed there
	case NoGitFor(m, j):
		// Before sleep: Takt never wakes a machine for a job it would lose.
		return Refusal{State: "needs setup: git isn't installed, and jobs get their code with it (see the note on " + m.Name + ")"}
	case m.LidClosed:
		return Refusal{State: LidClosedState(m, now), Busy: true}
	case m.WontWake() && (m.Asleep() || !m.Online):
		return Refusal{State: m.WontWakeWhy() + "; it takes jobs once it connects again"}
	case m.Asleep():
		return Refusal{State: "asleep since " + m.AsleepSince.Local().Format("15:04") + "; Takt wakes it when work needs it", Busy: true}
	case WaitsForVMs(m) && !j.Here:
		return Refusal{State: MacVMsNotReady(m, j)}
	case m.Off():
		return Refusal{State: OffState(m, now)}
	case !m.Online:
		return Refusal{State: "offline"}
	}
	if triedRecently(j, m, now) {
		return Refusal{State: "already tried after infra failure"}
	}
	if r := refuseFeatures(m, j, n); r != (Refusal{}) {
		return r
	}
	if !fitsDocker(m, j, n) {
		switch {
		case m.Docker == nil && NativeWindows(m):
			return Refusal{State: windowsLinuxVMState(m)}
		case m.Docker == nil:
			return Refusal{State: NoDockerState(m)}
		case j.Container.GPU && !m.HasFeature("cuda"):
			if why := GPUCapMissing(m, "cuda"); why != "" {
				return Refusal{State: "needs cuda: " + why}
			}
			return Refusal{State: "needs cuda: no NVIDIA GPU here"}
		case len(j.Container.Compose) > 0 && !m.Docker.Compose:
			return Refusal{State: "no docker compose for sidecars"}
		default:
			return dockerTooSmall(m, j, n)
		}
	}
	vmJob := takesOnlyMacJobs(m) && !j.Here && j.Container == nil
	switch {
	case vmJob && !asksForMac(n):
		return Refusal{State: "a Mac runs only macOS jobs and container jobs (in its Linux VM)"}
	case vmJob && !m.HasFeature("macos-vm"):
		return Refusal{State: "its macOS image is still downloading", Busy: true}
	case IsWindowsVMJob(j) && !m.HasFeature("windows-vm") && !NativeWindows(m) && WindowsImageWhy(m) != "":
		return Refusal{State: WindowsImageWhy(m), Busy: true}
	case IsWindowsVMJob(j) && !m.HasFeature("windows-vm") && !NativeWindows(m):
		return Refusal{State: "runs no Windows VMs"}
	}
	if why := nativeWindowsRefusal(m, j); why != "" {
		return Refusal{State: why}
	}
	if why := windowsPlacementRefusal(m, j); why != "" {
		return Refusal{State: why}
	}
	if cores := minGrant(n.Cores); bookableCores(m) < cores {
		if d := InteractiveCores(m); d > 0 {
			return Refusal{State: fmt.Sprintf("has %d cores and keeps %d for interactive use", m.Cores, d), Need: fmt.Sprint(n.Cores)}
		}
		return Refusal{State: fmt.Sprintf("has %d cores", m.Cores), Need: fmt.Sprint(n.Cores)}
	}
	if m.MemTotalMB > 0 && bookableMemMB(m) < n.MemMB {
		if d := InteractiveMem(m); d > 0 {
			return Refusal{State: fmt.Sprintf("has %s memory and keeps %s for interactive use", fmtGB(m.MemTotalMB), fmtGB(d)), Need: fmtGB(n.MemMB)}
		}
		return Refusal{State: fmt.Sprintf("has %s memory in all", fmtGB(m.MemTotalMB)), Need: fmtGB(n.MemMB)}
	}
	if total := m.TotalGPUMemMB(n.Features...); n.GPUMemMB > 0 && total < n.GPUMemMB {
		return Refusal{State: fmt.Sprintf("has %s GPU memory in all", fmtGB(total)), Need: fmtGB(n.GPUMemMB)}
	}
	return Refusal{}
}

// StoppedFor says whether m, not used (Run jobs here off), turns j away. It
// takes only a job sent to it by name (takt run --machine) from the
// coordinator's machine: whoever sits there tests the machine before using
// it for the fleet.
func StoppedFor(m model.Machine, j model.Job) bool {
	return m.Paused() && !PinnedFromCoordinator(m, j)
}

// NoGitFor says whether m, a Linux or macOS machine whose worker has no
// git, would lose j: its code is shipped to the machine as a git snapshot.
// A --here job runs in its folder as it is, and a Windows job's VM gets its
// code itself, so neither needs git there.
func NoGitFor(m model.Machine, j model.Job) bool {
	return m.NoGit() && !j.Here && j.SnapshotRef != "" && !InWindowsVM(m, j)
}

// NoDockerState is the wait line for a container job on m, which has no
// Docker daemon Takt can use: what its worker says is wrong and the
// command that fixes it, when it says.
func NoDockerState(m model.Machine) string {
	for _, r := range m.Readiness {
		if r.What == "Docker" && r.Blocking {
			s := "needs setup (Docker: " + r.Detail + ")"
			if r.Fix != "" {
				s += "; on " + m.Name + ": " + r.Fix
			}
			return s
		}
	}
	return "no Docker daemon"
}

// PinnedFromCoordinator says whether j was sent to m by name (takt run
// --machine) from the coordinator's own machine, over its socket.
func PinnedFromCoordinator(m model.Machine, j model.Job) bool {
	return j.PinMachine != "" && j.Submitter == "" && !j.Here && m.HasFeature("on:"+j.PinMachine)
}

// imageFeatures are features a container job's own image provides: its
// browser runs inside the container, so the host's (or its absence) says
// nothing about whether the job can run there. The worker checks the image
// has one before running the job.
var imageFeatures = map[string]bool{"browser": true, "chrome": true}

// refuseFeatures says which of the features n asks for m lacks. A Mac that
// runs jobs in VMs meets the macOS ones inside its VM, not on its host.
func refuseFeatures(m model.Machine, j model.Job, n model.Needs) Refusal {
	for _, req := range n.Features {
		if j.Container != nil && !j.Here && imageFeatures[req] {
			continue
		}
		if req == WindowsNative {
			continue // a placement rule, not a feature (windowsPlacementRefusal)
		}
		if takesOnlyMacJobs(m) && macVMFeatures[req] {
			if (req == "xcode" || req == "ios-simulator") && !m.HasFeature("macos-vm-xcode") {
				return Refusal{State: "its Xcode image is still downloading", Busy: true}
			}
			continue
		}
		if !m.HasFeature(req) {
			if why := GPUCapMissing(m, req); why != "" {
				return Refusal{State: "needs " + model.GPUCapability(req) + ": " + why}
			}
			if why := WindowsImageWhy(m); why != "" && (req == "windows-vm" || req == "windows") {
				return Refusal{State: why, Busy: true} // Windows VMs on, its image not ready yet
			}
			return Refusal{State: "missing feature " + req}
		}
	}
	return Refusal{}
}

// FeaturesFit says whether m has, or is getting (an image still
// downloading), every feature n asks for that j's host must provide.
func FeaturesFit(m model.Machine, j model.Job, n model.Needs) bool {
	r := refuseFeatures(m, j, n)
	return r == Refusal{} || r.Busy
}

// VMDiskGrowingState is why a container job waits while its Mac has its
// Linux VM stopped to grow the VM's disk, a minute or two.
const VMDiskGrowingState = "Linux VM is growing its disk"

// DiskFullState is why a job waits while the disk its machine's jobs write
// to is nearly full: one more could fill it and take the machine down. Its
// worker frees what is Takt's meanwhile.
var DiskFullState = fmt.Sprintf("has less than %d%% of its disk free", paths.MinFreePercent)

func refuseNow(m model.Machine, u Usage, j model.Job, n model.Needs) Refusal {
	if InDockerVM(m, j) && m.VMDiskGrowing() {
		return Refusal{State: VMDiskGrowingState, Busy: true}
	}
	if !j.Here && m.DiskFull(paths.MinFreePercent) {
		return Refusal{State: DiskFullState, Busy: true}
	}
	if takesOnlyMacJobs(m) && isMacVMJob(j) && u.MacJobs >= MaxMacVMs {
		return Refusal{State: "runs two macOS VMs already, the most Apple allows", Busy: true}
	}
	if InWindowsVM(m, j) && u.WinJobs >= MaxWindowsVMs {
		return Refusal{State: fmt.Sprintf("runs %d Windows VMs already, the most Takt runs on one machine", MaxWindowsVMs), Busy: true}
	}
	if !coresFit(m, u, n) {
		free := max(bookableCores(m)-u.Cores, 0)
		busy := ""
		if free > 0 && m.CPUUsePct > 0 {
			// Free cores it won't use: the CPU is what is busy. With none
			// free, the reservations say it all.
			busy = fmt.Sprintf(" and CPU %.0f%% busy", m.CPUUsePct)
		}
		if d := InteractiveCores(m); d > 0 {
			busy += fmt.Sprintf(", %d more kept for interactive use", d)
		}
		return Refusal{State: fmt.Sprintf("%d of %d cores free%s", free, m.Cores, busy), Need: fmt.Sprint(n.Cores), Busy: true}
	}
	if free := bookableMemMB(m) - u.MemMB; m.MemTotalMB > 0 && free < n.MemMB {
		have := fmtOf(free, m.MemTotalMB)
		if free > 0 && fmtGB(free) == fmtGB(n.MemMB) {
			// "16 GB free, needs 16 GB" reads as if it fits: show the
			// fraction that's missing.
			have = fmt.Sprintf("%.1f GB of %s", float64(free)/1024, fmtGB(m.MemTotalMB))
		}
		if d := InteractiveMem(m); d > 0 {
			return Refusal{State: have + " memory unreserved, " + fmtGB(d) + " more kept for interactive use", Need: fmtGB(n.MemMB), Busy: true}
		}
		return Refusal{State: have + " memory unreserved", Need: fmtGB(n.MemMB), Busy: true}
	}
	// What is really free must cover the job and the headroom. A container
	// job in a Docker VM uses the VM's memory, which the host counts as taken.
	headroom := memHeadroomMB(m)
	if InDockerVM(m, j) {
		if m.Docker.MemMB > 0 && m.Docker.MemMB-u.VMMemMB < n.MemMB {
			return Refusal{State: "Linux VM has " + fmtOf(m.Docker.MemMB-u.VMMemMB, m.Docker.MemMB) + " memory free", Need: fmtGB(n.MemMB), Busy: true}
		}
	} else if m.MemAvailMB > 0 && m.MemAvailMB < n.MemMB+headroom {
		kept := " kept for the system"
		if m.InteractiveMode() {
			kept = " kept for interactive use"
		}
		return Refusal{State: fmtGB(m.MemAvailMB) + " memory free right now", Need: fmtGB(n.MemMB) + " plus " + fmtGB(headroom) + kept, Busy: true}
	}
	if m.MemPSI >= MaxMemPSI {
		return Refusal{State: fmt.Sprintf("memory pressure %.0f%%", m.MemPSI), Busy: true}
	}
	if n.GPUMemMB > 0 && m.TotalGPUMemMB(n.Features...)-u.GPUMemMB < n.GPUMemMB {
		return Refusal{State: "GPU VRAM full", Busy: true}
	}
	return Refusal{}
}

// InDockerVM reports a container job on a machine whose Docker runs in a VM:
// a Mac's Linux VM, or a Windows machine's WSL 2 distro.
func InDockerVM(m model.Machine, j model.Job) bool {
	return j.Container != nil && (m.OS == "darwin" || NativeWindows(m)) && m.Docker != nil
}

// fitsDocker checks a container job against the machine's Docker engine,
// which on macOS is a VM smaller than the machine.
func fitsDocker(m model.Machine, j model.Job, n model.Needs) bool {
	if j.Container == nil {
		return true
	}
	if m.Docker == nil {
		return false
	}
	// A devcontainer's hostRequirements.gpu means cuda: Docker's NVIDIA
	// runtime alone isn't enough (it outlives a card that moved away).
	if j.Container.GPU && !m.HasFeature("cuda") {
		return false
	}
	if len(j.Container.Compose) > 0 && !m.Docker.Compose {
		return false
	}
	if m.Docker.CPUs > 0 && m.Docker.CPUs < minGrant(n.Cores) {
		return false
	}
	return m.Docker.MemMB <= 0 || m.Docker.MemMB >= n.MemMB
}

// dockerTooSmall says which of the Docker engine's limits a container job
// exceeds. Only a Docker that runs in a VM (macOS) is called a VM: on Linux the
// engine is the host itself, so the limit is the machine's.
func dockerTooSmall(m model.Machine, j model.Job, n model.Needs) Refusal {
	engine := "Docker"
	if InDockerVM(m, j) {
		engine = "Linux VM"
	}
	if cores := minGrant(n.Cores); m.Docker.CPUs > 0 && m.Docker.CPUs < cores {
		return Refusal{State: fmt.Sprintf("%s has %d cores", engine, m.Docker.CPUs), Need: fmt.Sprint(cores)}
	}
	return Refusal{State: fmt.Sprintf("%s has %s memory", engine, fmtGB(m.Docker.MemMB)), Need: fmtGB(n.MemMB)}
}

// RunsKind says whether m runs the kind of work j is, with needs n,
// whatever it is doing now and however busy it is: its features, OS and
// VMs. Fleet capabilities ask it of each machine as it is and as it would
// be after a setting change. A Windows machine without Git for Windows
// runs Windows jobs once someone installs it (nativeWindowsRefusal).
func RunsKind(m model.Machine, j model.Job, n model.Needs) bool {
	switch {
	case m.EphemeralJob != "":
		return false // a Windows job's VM runs its own job only
	case WaitsForVMs(m) && !j.Here:
		return false
	case takesOnlyMacJobs(m) && !j.Here && j.Container == nil && (!asksForMac(n) || !m.HasFeature("macos-vm")):
		return false // host work stays off a Mac; macOS jobs need its macOS image
	case !FeaturesFit(m, j, n):
		return false
	case IsWindowsVMJob(j) && !m.HasFeature("windows-vm") && !NativeWindows(m):
		return false // a Windows job's own VM takes no other job
	case NativeWindows(m) && !j.Here && !IsWindowsVMJob(j) && j.Container == nil:
		return false // a Windows machine runs Windows jobs, and container jobs in its Linux VM
	case NativeWindows(m) && j.Container == nil && slices.Contains(n.Features, "linux"):
		return false // its Linux is the VM containers run in, never the machine itself
	case NativeWindows(m) && wslGPUJob(j, n):
		return false // its GPUs are Windows', not its Linux VM's
	case windowsPlacementRefusal(m, j) != "":
		return false // a declared project's jobs in VMs, windows-native on Windows machines
	case j.Container != nil && (m.Docker == nil || (j.Container.GPU && !m.HasFeature("cuda"))):
		return false
	}
	return true
}

// WaitsForVMs says whether m is a Mac that runs jobs in neither VM yet: it
// stays stock (no Homebrew, Docker or Xcode), so it takes no jobs until its
// macOS image or its Linux VM is there.
func WaitsForVMs(m model.Machine) bool {
	return m.OS == "darwin" && !m.HasFeature("macos-vm") && m.Docker == nil
}

// MacVMsNotReady says why a Mac whose VMs aren't ready yet (WaitsForVMs)
// can't take j, in a newcomer's words: a container job waits for its
// Linux VM, any other for its macOS VM, each with the download under way
// when the Mac reports one, or the setting that turns it on.
func MacVMsNotReady(m model.Machine, j model.Job) string {
	for _, r := range m.Readiness {
		if r.What == model.VMsUnsupportedWhat {
			return "this Mac can't run VMs: " + r.Detail
		}
	}
	progress := func(what string) string {
		for _, r := range m.Readiness {
			if r.What == what && r.Detail != "" {
				return ": " + r.Detail
			}
		}
		return ""
	}
	if j.Container != nil {
		if !m.LinuxVMOn() {
			return "it runs container jobs in its Linux VM, which is off (takt machine set " + m.Name + " --linux-vm on)"
		}
		return "its Linux VM is getting ready" + progress("Linux VM image") + " (the first time takes a few minutes)"
	}
	if !m.MacOSVMsOn() {
		return "it runs macOS jobs in VMs, which are off (takt machine set " + m.Name + " --macos on)"
	}
	return "its macOS VM is getting ready" + progress("macOS image") + " (the first time, a download of about 27 GB)"
}

// macVMFeatures are needs a Mac running jobs in Tart VMs meets inside the
// VM (the image has Xcode and its simulators), not on its stock host.
var macVMFeatures = map[string]bool{"darwin": true, "macos": true, "xcode": true, "ios-simulator": true, "metal": true}

// takesOnlyMacJobs says whether m is a Mac that runs jobs only in VMs:
// macOS jobs each in a fresh macOS VM, container jobs in its Linux VM that
// starts on demand. Nothing runs on its stock host.
func takesOnlyMacJobs(m model.Machine) bool {
	return m.OS == "darwin" && (m.HasFeature("macos-vm") || m.Docker != nil)
}

// isMacVMJob says whether j would run in a macOS VM on a Mac (not in its
// Linux VM): Apple's two-VM limit counts these.
func isMacVMJob(j model.Job) bool {
	return j.Container == nil && !j.Here // a --here job runs on the Mac itself
}

func asksForMac(n model.Needs) bool {
	for _, f := range n.Features {
		if macVMFeatures[f] {
			return true
		}
	}
	return false
}

// MaxMacVMs is how many macOS VMs one Mac may run at once.
const MaxMacVMs = 2

// MaxWindowsVMs is how many Windows VMs one KVM host runs at once, and a
// Windows VM's least memory and cores (Windows 11's minimum).
const (
	MaxWindowsVMs     = 2
	MinWindowsVMMemMB = 4096
	MinWindowsVMCores = 2
)

// IsWindowsVMJob says whether j is a Windows job: it asks for windows and
// ships its checkout (a --here job runs on its machine). It runs natively
// on a Windows machine that joined the fleet, else in a fresh VM on a KVM
// host (InWindowsVM).
func IsWindowsVMJob(j model.Job) bool {
	if j.Here || j.Container != nil {
		return false
	}
	for _, f := range j.Needs.Features {
		if f == "windows" || f == "windows-vm" || f == WindowsNative {
			return true
		}
	}
	return false
}

// TriedAvoidFor is how long a job keeps off a machine an attempt of it
// failed on for the machine's sake: long enough for another machine to
// take it, never so long that it waits for good while that machine idles.
const TriedAvoidFor = 10 * time.Minute

// triedRecently says whether j failed on m less than TriedAvoidFor ago.
func triedRecently(j model.Job, m model.Machine, now time.Time) bool {
	if j.TriedAt.IsZero() || now.Sub(j.TriedAt) >= TriedAvoidFor {
		return false
	}
	for _, tried := range j.TriedMachines {
		if tried == m.Name {
			return true
		}
	}
	return false
}

// CPUOvercommit is how far past its cores a machine's reservations may go
// while its real CPU use stays under MaxCPUUsePct. Cores are a weight, not a
// cap: an overcommitted machine runs jobs a little slower, never kills them,
// and a higher priority keeps its larger weight.
const (
	CPUOvercommit = 2.0
	MaxCPUUsePct  = 85.0
)

// coresFit says whether a job's cores fit: within the machine's cores, or
// past them up to CPUOvercommit while measured CPU leaves room for the job.
// In Interactive mode both leave out the cores kept for the person at it: the
// reservations stay within the rest, and measured CPU under their share.
func coresFit(m model.Machine, u Usage, n model.Needs) bool {
	total := m.Cores
	cores := bookableCores(m)
	if total <= 0 || cores-u.Cores >= n.Cores {
		return true
	}
	if float64(u.Cores+n.Cores) > float64(cores)*CPUOvercommit || m.CPUUsePct <= 0 {
		return false
	}
	// The last reading plus what this round already placed, plus this job.
	projected := m.CPUUsePct + 100*float64(u.fresh+n.Cores)/float64(total)
	return projected <= maxCPUUsePct(m)
}

// maxCPUUsePct is the measured CPU use past which m takes no more
// overcommitted jobs: MaxCPUUsePct, or in Interactive mode the bookable share.
func maxCPUUsePct(m model.Machine) float64 {
	limit := MaxCPUUsePct
	if total := m.Cores; total > 0 && InteractiveCores(m) > 0 {
		limit = min(limit, 100*float64(bookableCores(m))/float64(total))
	}
	return limit
}
