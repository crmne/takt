package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"takt.now/takt/internal/model"
	"takt.now/takt/internal/registry"
	"takt.now/takt/internal/sched"
)

// One KVM host in the fleet builds the Windows image; the others pull it.
// Before a host downloads anything it asks the coordinator, which hands out
// one lease per architecture: the leaseholder builds, verifies and pushes
// the image to the coordinator's registry, the others wait for it ("waiting
// for workstation to build the Windows image (34%)") and then pull it. When the
// registry can't hold the image, every host builds its own. A machine
// someone stopped using, or a laptop on battery, neither builds nor pulls:
// only machines that could run Windows jobs get the image.

func askLease(op, detail string, pct int, size int64) (WinLeaseReply, error) {
	if WindowsImageLease == nil {
		return WinLeaseReply{}, ErrNoLease
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return WindowsImageLease(ctx, WinLeaseRequest{Op: op, Arch: runtime.GOARCH, Format: winImageFormat, Detail: detail, Percent: pct, Size: size, PullOnly: winHostPullsOnly})
}

// winImageRegistry is how this host reaches the coordinator's registry:
// what the coordinator handed its own machine, else this worker's link.
func winImageRegistry(r WinLeaseReply) *registry.Access {
	if r.Registry != nil {
		return r.Registry
	}
	return registryFor(ExecRequest{})
}

// winKeeperNote is the keeper's last word for the dashboard, in
// dir/keeper.json: the probe runs in another process.
type winKeeperNote struct {
	Detail  string    `json:"detail,omitempty"`
	Percent int       `json:"percent,omitempty"`
	At      time.Time `json:"at"`
}

func writeKeeperNote(dir, detail string, pct int) {
	_ = os.MkdirAll(dir, 0o755)
	raw, _ := json.Marshal(winKeeperNote{Detail: detail, Percent: pct, At: time.Now()})
	tmp := filepath.Join(dir, fmt.Sprintf("keeper.json.%d.tmp", os.Getpid()))
	if os.WriteFile(tmp, raw, 0o644) == nil {
		_ = os.Rename(tmp, filepath.Join(dir, "keeper.json"))
	}
}

func readKeeperNote(dir string) winKeeperNote {
	var n winKeeperNote
	if raw, err := os.ReadFile(filepath.Join(dir, "keeper.json")); err == nil {
		_ = json.Unmarshal(raw, &n)
	}
	if time.Since(n.At) > 5*time.Minute {
		return winKeeperNote{} // a keeper that stopped (the worker went away)
	}
	return n
}

// winImagePlan is what the dashboard says about the image, and whether the
// keeper should get one.
type winImagePlan struct {
	Ready bool             // jobs can run here
	Need  bool             // ask the coordinator for an image now
	Note  *model.ReadyItem // what the dashboard says, if anything
}

// planWindowsImage is the image's state on this host: none (the keeper
// asks the coordinator, which says build, pull or wait), being built or
// pulled, failed (tried again after an hour), or ready. The note never
// blocks the machine: only Windows jobs wait for the image.
func planWindowsImage(now time.Time, cur *winImage, st winBuildState, busy bool, keeper winKeeperNote) winImagePlan {
	p := winImagePlan{Ready: cur.usable()}
	note := func(detail string, pct int) {
		p.Note = &model.ReadyItem{What: "Windows image", Detail: detail, Percent: pct}
	}
	switch {
	case p.Ready:
	case busy:
		note(st.progress())
	case st.Error != "" && now.Before(st.NextTry):
		// A failure waits for its retry; the coordinator's event log has
		// it once, and the note says it to the jobs waiting here. The next
		// try counts from now, not by this host's clock, which may be off.
		note(sched.ImageFailed+st.Error+"; next try in "+untilWords(st.NextTry.Sub(now)), 0)
	default:
		p.Need = true
		if keeper.Detail != "" {
			note(keeper.Detail, keeper.Percent)
		}
	}
	return p
}

// untilWords says how long d is, to the minute: "9 min", "1 h 50 min".
func untilWords(d time.Duration) string {
	m := int((d + time.Minute - 1) / time.Minute)
	switch {
	case m < 1:
		return "a moment"
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

// windowsReadiness is this machine's note about Windows VMs: what it needs
// installed, or how far its image is.
func windowsReadiness() []model.ReadyItem {
	if !windowsVMsWanted() {
		return nil
	}
	if item, bad := windowsHostProblem(); bad {
		if !windowsVMsAsked() {
			// On only by default, until the coordinator decides (off,
			// without an image): nobody asked for Windows VMs here, so
			// status doesn't tell them to install libvirt. takt
			// capabilities says how, for someone who wants them.
			return nil
		}
		return []model.ReadyItem{item}
	}
	dir := windowsImageDir()
	plan := planWindowsImage(time.Now(), currentWindowsImage(dir), readWinBuildState(dir), winBuildRunning(dir), readKeeperNote(dir))
	if plan.Note == nil {
		return nil
	}
	return []model.ReadyItem{*plan.Note}
}

// windowsVMReady says whether this machine runs Windows jobs now: its
// tools are in and its image is here.
func windowsVMReady() bool {
	if !windowsVMsWanted() {
		return false
	}
	if _, bad := windowsHostProblem(); bad {
		return false
	}
	return currentWindowsImage(windowsImageDir()).usable()
}

// onBattery says whether this machine runs on its battery now: it has one
// and no mains supply is online.
func onBattery() bool {
	if runtime.GOOS == "windows" {
		return windowsOnBattery()
	}
	return onBatteryIn("/sys/class/power_supply")
}

func onBatteryIn(root string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	battery, mains := false, false
	for _, e := range entries {
		typ, _ := os.ReadFile(filepath.Join(root, e.Name(), "type"))
		switch strings.TrimSpace(string(typ)) {
		case "Battery":
			if scope, _ := os.ReadFile(filepath.Join(root, e.Name(), "scope")); strings.TrimSpace(string(scope)) != "Device" {
				battery = true // not a mouse's
			}
		case "Mains", "USB":
			if on, _ := os.ReadFile(filepath.Join(root, e.Name(), "online")); strings.TrimSpace(string(on)) == "1" {
				mains = true
			}
		}
	}
	return battery && !mains
}

// keepWindowsImage gets this host its Windows image when it can run
// Windows VMs: from the coordinator's registry, or by building it when the
// coordinator says this host is the one to. The build and the pull run as
// processes of their own, so they survive worker restarts.
// It runs on every machine that could have Windows VMs, and does nothing
// while they are off: turning them on starts the image within a minute.
func keepWindowsImage(ctx context.Context) {
	if !windowsVMsCapable() {
		return
	}
	go holdAwakeWhileVMsWork(ctx)
	for {
		maintainWindowsImage()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// kickWindowsImage gets the image at once after Windows VMs were turned on:
// the build or pull it starts runs as a unit of its own, so it outlives the
// short `takt worker capabilities` process that turned them on. Tests
// replace it.
var kickWindowsImage = maintainWindowsImage

func maintainWindowsImage() {
	// Before the first coordinator decision, probe existing images only.
	if !windowsVMsAsked() || !windowsVMsWanted() {
		return
	}
	if _, bad := windowsHostProblem(); bad {
		return
	}
	dir := windowsImageDir()
	busy := winBuildRunning(dir)
	plan := planWindowsImage(time.Now(), currentWindowsImage(dir), readWinBuildState(dir), busy, winKeeperNote{})
	if !busy {
		pruneWindowsImages(dir)
		if plan.Ready {
			_ = os.RemoveAll(filepath.Join(dir, "pull")) // a failed pull's partial blobs
		}
	}
	if !plan.Need {
		return
	}
	if onBattery() {
		writeKeeperNote(dir, "waits for mains power before it gets the Windows image", 0)
		return
	}
	if free := freeGB(dir); free >= 0 && free < winMinFreeGB {
		writeKeeperNote(dir, fmt.Sprintf("needs %d GB free in %s to get the Windows image, has %d GB", winMinFreeGB, dir, free), 0)
		return
	}
	reply, err := askLease("ask", "", 0, 0)
	if errors.Is(err, ErrNoLease) {
		reply = WinLeaseReply{Action: "build"} // an older coordinator: build here, as before
	} else if err != nil {
		writeKeeperNote(dir, "can't ask the coordinator about the Windows image: "+firstLine(err.Error()), 0)
		return
	}
	if reply.Action == "build" && winHostPullsOnly {
		// A coordinator from before Windows hosts: it hands the lease to
		// whoever asks first.
		reply = WinLeaseReply{Action: "wait", Why: "the coordinator's Takt is too old to share the Windows image with a Windows host (update it)"}
	}
	switch reply.Action {
	case "build":
		writeKeeperNote(dir, "starting the build", 0)
		if err := spawnWindowsImageJob(dir, "build"); err != nil {
			fmt.Fprintf(os.Stderr, "takt worker: couldn't start the Windows image build: %v\n", err)
		}
	case "pull":
		writeKeeperNote(dir, "starting the download from the coordinator", 0)
		if err := spawnWindowsImageJob(dir, "pull", reply.Tag); err != nil {
			fmt.Fprintf(os.Stderr, "takt worker: couldn't start the Windows image download: %v\n", err)
		}
	case "wait":
		detail := "waiting for " + reply.Holder + " to build the Windows image"
		if reply.Holder == "" {
			detail = sched.WaitingForImage + reply.Why
		}
		if reply.Percent > 0 {
			detail += fmt.Sprintf(" (%d%%)", reply.Percent)
		}
		writeKeeperNote(dir, detail, 0)
	default: // stop: a machine someone stopped using gets nothing
		writeKeeperNote(dir, "", 0)
	}
}

// spawnWindowsImageJob starts `takt worker windows-image <args>` (a build
// or a pull) as a unit in takt-jobs.slice, or a session of its own without
// systemd.
func spawnWindowsImageJob(dir string, args ...string) error {
	exe, err := workerExecutable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	unit := "takt-windows-image-" + args[0]
	if args[0] == "share-project" && len(args) > 1 {
		unit += "-" + sanitizeUnit(args[1]) // one a project image
	}
	_, err = startBackground(background{
		unit:        unit,
		slice:       "takt-jobs.slice",
		description: "Takt: " + args[0] + " the Windows image",
		maxSec:      14400,
	}, append([]string{exe, "worker", "windows-image"}, args...)...)
	return err
}

// removeWindowsImage is what turning Windows VMs off does here: it stops
// the image build or download (by the PID in its lock) and the VMs that
// build boots, and deletes the image, its downloads and its state. A job VM
// still running keeps the jobs directory (its overlay) until it ends.
func removeWindowsImage() []string {
	return removeWindowsImageIn(windowsImageDir())
}

func removeWindowsImageIn(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		return nil
	}
	var lines []string
	if winBuildRunning(dir) {
		if pid := buildLockPID(dir); pid > 0 && pid != os.Getpid() {
			stopProcess(pid, false)
			for i := 0; i < 20 && winBuildRunning(dir); i++ {
				time.Sleep(500 * time.Millisecond)
			}
			if winBuildRunning(dir) {
				stopProcess(pid, true)
			}
			lines = append(lines, fmt.Sprintf("stopped the Windows image build or download (process %d)", pid))
		}
	}
	jobsLive := false
	if winHV.Usable() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		running := map[string]bool{}
		if names, err := winHV.List(ctx); err == nil {
			for _, n := range names {
				running[n] = true
			}
		}
		// Only the domains of this directory's builds: another Takt's on
		// this machine (a test's, a second coordinator's) are not ours.
		imgs, _ := os.ReadDir(filepath.Join(dir, "images"))
		for _, e := range imgs {
			for _, n := range []string{winBuildPrefix + e.Name(), winCheckPrefix + e.Name()} {
				if running[n] {
					_ = winHV.Destroy(ctx, n)
					lines = append(lines, "stopped "+n)
				}
			}
		}
		projects, _ := os.ReadDir(winProjectsDir(dir))
		for _, e := range projects {
			if n := winSetupPrefix + e.Name(); running[n] {
				_ = winHV.Destroy(ctx, n)
				lines = append(lines, "stopped "+n)
			}
		}
		// A job attempt's setup VM reads the image this deletes: it goes
		// too, and its job runs again elsewhere.
		for n := range running {
			if !strings.HasPrefix(n, winSetupPrefix) {
				continue
			}
			if job, attempt, ok := winAttemptOfDomain(n); ok && fileExists(filepath.Join(JobRuntimeDir(job, attempt), "req.json")) {
				_ = winHV.Destroy(ctx, n)
				lines = append(lines, "stopped "+n)
			}
		}
		jobs, _ := os.ReadDir(filepath.Join(dir, "jobs"))
		for _, e := range jobs {
			jobsLive = jobsLive || running[e.Name()]
		}
	}
	size := dirSize(dir)
	for _, e := range entries {
		if e.Name() == "jobs" && jobsLive {
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, e.Name()))
	}
	if !jobsLive {
		_ = os.Remove(dir)
	}
	lines = append(lines, fmt.Sprintf("Windows VMs are off: deleted the Windows image and its downloads (%s)", humanBytes(size)))
	return lines
}

// buildLockPID is the process holding dir's build lock, or 0.
func buildLockPID(dir string) int {
	raw, err := os.ReadFile(filepath.Join(dir, "build.lock"))
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	return pid
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			n += allocatedBytes(p) // disks are sparse: what they take on disk
		}
		return nil
	})
	return n
}

// pruneWindowsImages deletes images other than the current one once no
// Windows VM runs (a running job's overlay reads from its image).
func pruneWindowsImages(dir string) {
	entries, err := os.ReadDir(filepath.Join(dir, "images"))
	if err != nil {
		return
	}
	cur := currentWindowsImage(dir)
	if cur == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	running, err := winHV.List(ctx)
	if err != nil {
		return
	}
	for _, n := range running {
		if strings.HasPrefix(n, "takt-win") {
			return
		}
	}
	for _, e := range entries {
		p := filepath.Join(dir, "images", e.Name())
		if !sameImageDir(p, cur.Dir) {
			_ = os.RemoveAll(p)
		}
	}
}

// sameImageDir reports whether a and b refer to the same directory, even when
// one path goes through a symlink (for example a symlinked cache disk) and the
// other was resolved with filepath.EvalSymlinks.
func sameImageDir(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		if rb, err := filepath.EvalSymlinks(b); err == nil && ra == rb {
			return true
		}
	}
	fiA, errA := os.Stat(a)
	fiB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fiA, fiB)
}

// pullWindowsImageInto fetches the shared image into dir and makes it
// current: download, unpack the disk, check it boots like a job's VM.
func PullWindowsImage(ctx context.Context, dir, tag string, log func(string, ...any), set func(func(*winBuildState))) error {
	reply, err := askLease("ask", "", 0, 0)
	if err != nil && !errors.Is(err, ErrNoLease) {
		return err
	}
	acc := winImageRegistry(reply)
	if acc == nil {
		return errors.New("no way to reach the coordinator's registry")
	}
	addr, closeProxy, err := openRegistry(ctx, *acc)
	if err != nil {
		return err
	}
	defer closeProxy()
	stamp := time.Now().Format("20060102-150405")
	vdir := filepath.Join(dir, "images", stamp)
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(vdir)
		}
	}()
	set(func(s *winBuildState) {
		*s = winBuildState{Phase: "downloading", What: winPullWhat}
	})
	log("downloading %s from the coordinator", tag)
	// Blobs download into dir/pull, which a failed pull leaves for the
	// next to resume: a deploy restarting the coordinator, or a slow link,
	// never sends a host back to the start of the 9 GB disk.
	parts := filepath.Join(dir, "pull")
	rate := &pullRate{what: "pulling the Windows image", every: 30 * time.Second, say: log}
	var total int64
	img, err := pullWindowsImage(ctx, "http://"+addr, tag, vdir, parts, func(done, t int64) {
		total = t
		rate.tell(done, t)
		set(func(s *winBuildState) { s.Done, s.Total = done, t })
	}, log)
	if err != nil {
		return err
	}
	_ = os.RemoveAll(parts)
	log("%s", rate.summary(total))
	set(func(s *winBuildState) { *s = winBuildState{Phase: "unpacking"} })
	log("unpacking the disk")
	shared := filepath.Join(vdir, "disk-shared.qcow2")
	if out, err := qemuImgCmd(ctx, "convert", "-O", "qcow2", shared, img.disk()).CombinedOutput(); err != nil {
		return fmt.Errorf("qemu-img convert: %v: %s", err, strings.TrimSpace(string(out)))
	}
	_ = os.Remove(shared)
	// The firmware is this host's: its OVMF, and its variables template
	// when the shared one is for a firmware of another size (Windows then
	// boots from the disk's fallback loader).
	code, varsTemplate, found := findOVMF()
	if !found {
		return errors.New("no OVMF firmware here")
	}
	img.Code = code
	if a, b := fileSize(img.vars()), fileSize(varsTemplate); a != b {
		if err := copyVMFile(varsTemplate, img.vars()); err != nil {
			return err
		}
	}
	set(func(s *winBuildState) { *s = winBuildState{Phase: "checking"} })
	if err := checkWinImage(ctx, dir, stamp, &img, log); err != nil {
		return err
	}
	if err := makeCurrent(dir, stamp, img); err != nil {
		return err
	}
	ok = true
	return nil
}

func fileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return -1
	}
	return st.Size()
}
