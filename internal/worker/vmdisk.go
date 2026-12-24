package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"takt.now/takt/internal/model"
)

// A VM Takt owns and runs container jobs in (a Mac's Linux VM, a Windows
// machine's WSL 2 distro) has a disk of its own that only Takt's jobs
// fill: a Mac's once reached 0 bytes free with 48 GB of images, 35 GB of
// build cache and 27 GB of volumes. Inside such a VM everything in Docker
// is Takt's, so the disk policy treats it all as Takt's own (ownedVM): the
// build cache and images and volumes no job made by name go by the same
// age rules, and least recently used first below keepFreePercent free. The
// host runs the VM's pass every DiskTidyEvery, at once when its last
// reading of the VM's disk is short, and the VM checks again before each
// job, refusing one it has no room for. The host keeps the last reading,
// which its probe reports so the dashboard and takt status show it.

// ownedVM says this takt runs inside a VM Takt owns (takt worker
// tidy-disk --vm, takt worker vm-container).
var ownedVM bool

// vmDiskName names the VM's disk for people.
const vmDiskName = "Linux VM"

// vmMinFreePercent is less than a machine's own minFreePercent: a VM's
// disk holds nothing but what its jobs need, and a full one takes no
// machine down.
const vmMinFreePercent = 5

// vmDiskFloorBytes: with less than this free (or vmMinFreePercent of
// the disk) after tidying, the VM takes no job: a build would fill it.
const vmDiskFloorBytes = 2 << 30

// vmDiskStale is how old the host's reading of the VM's disk gets before
// it reads it again (when the VM runs).
const vmDiskStale = 10 * time.Minute

// vmPressureTidyEvery bounds how often a short reading starts a pass.
const vmPressureTidyEvery = 15 * time.Minute

func vmDiskFile() string { return filepath.Join(linuxVMStateDir(), "disk.json") }

// saveVMDisk keeps a reading of the VM's disk on the host.
func saveVMDisk(free, size uint64) {
	if size == 0 {
		return
	}
	d := model.VMDisk{Name: vmDiskName, FreeBytes: free, SizeBytes: size, At: time.Now()}
	b, _ := json.Marshal(d)
	_ = os.MkdirAll(filepath.Dir(vmDiskFile()), 0o755)
	tmp := vmDiskFile() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, vmDiskFile())
	}
}

// loadVMDisk is the host's last reading of the VM's disk.
func loadVMDisk() (model.VMDisk, bool) {
	b, err := os.ReadFile(vmDiskFile())
	if err != nil {
		return model.VMDisk{}, false
	}
	var d model.VMDisk
	if json.Unmarshal(b, &d) != nil || d.SizeBytes == 0 {
		return model.VMDisk{}, false
	}
	return d, true
}

// vmDiskShort says whether a reading has less than keepFreePercent free.
func vmDiskShort(d model.VMDisk) bool {
	return d.SizeBytes > 0 && d.FreeBytes*100 < d.SizeBytes*keepFreePercent
}

// parseDF reads `df -B1 --output=avail,size <path>`: free and total bytes.
func parseDF(out string) (free, size uint64, ok bool) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	f := strings.Fields(lines[len(lines)-1])
	if len(f) != 2 {
		return 0, 0, false
	}
	a, err1 := strconv.ParseUint(f[0], 10, 64)
	s, err2 := strconv.ParseUint(f[1], 10, 64)
	if err1 != nil || err2 != nil || s == 0 {
		return 0, 0, false
	}
	return a, s, true
}

// vmDFCommand reads the VM's Docker disk, run inside it.
const vmDFCommand = `df -B1 --output=avail,size "$(docker info --format '{{.DockerRootDir}}' 2>/dev/null || echo /var/lib/docker)"`

var errVMNotRunning = errors.New("the Linux VM isn't running")

// readVMTidy reads what `takt worker tidy-disk --vm` printed in the VM
// (its log, then its report as JSON), keeps its reading of the VM's disk
// and returns the report.
func readVMTidy(out string, err error, log io.Writer) tidyReport {
	if err != nil {
		if !errors.Is(err, errVMNotRunning) {
			fmt.Fprintf(log, "takt: couldn't tidy the Linux VM's disk: %s\n", lastLines(err.Error(), 1))
		}
		return tidyReport{}
	}
	var rep tidyReport
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if json.Unmarshal([]byte(lines[len(lines)-1]), &rep) != nil {
		fmt.Fprintln(log, "takt: the Linux VM's takt didn't say what it freed")
		return tidyReport{}
	}
	if t := rep.total(); t > 0 {
		fmt.Fprintf(log, "takt: freed %d MB in the Linux VM\n", t>>20)
	}
	saveVMDisk(rep.DiskFree, rep.DiskSize)
	return rep
}

// vmGrowPlan is what Takt does about a short VM disk: it grows it from
// From to To GB by itself (To > From), or someone runs Fix, which Why
// introduces at the end of the note.
type vmGrowPlan struct {
	From, To int
	Fix, Why string
}

// vmDiskGrowth is what the host keeps while it has the VM stopped to grow
// its disk, the process doing it named so a crash leaves no lasting state.
type vmDiskGrowth struct {
	From int       `json:"from"`
	To   int       `json:"to"`
	PID  int       `json:"pid"`
	At   time.Time `json:"at"`
}

// vmDiskNote is the note takt status and the dashboard show while the VM's
// disk is short, or Takt is growing it: what Takt does about it, or how to
// give it more room. The card shows What before Detail, so Detail doesn't
// name the VM again.
func vmDiskNote(d model.VMDisk, p vmGrowPlan) (model.ReadyItem, bool) {
	what := d.Name + " disk"
	if d.GrowToGB > 0 {
		// Not Info: the dashboard adds that only the jobs that need it wait.
		return model.ReadyItem{What: what, Detail: fmt.Sprintf("growing from %d GB to %d GB: Takt stopped the VM for it and starts it again in a minute or two", d.GrowFromGB, d.GrowToGB)}, true
	}
	if !vmDiskShort(d) {
		return model.ReadyItem{}, false
	}
	detail := fmt.Sprintf("%d%% free (%s of %s) at %s. Takt removes its oldest images, build cache and volumes there hourly and before each job, and the VM takes no job with less than %d%% or 2 GB free",
		d.FreePercent(), fmtBytes(d.FreeBytes), fmtBytes(d.SizeBytes), d.At.Local().Format("15:04"), vmMinFreePercent)
	fix := ""
	switch {
	case p.To > p.From:
		detail += fmt.Sprintf("; Takt grows it from %d GB to %d GB once no job runs in it", p.From, p.To)
	case p.Fix != "":
		detail += p.Why
		fix = p.Fix
	}
	return model.ReadyItem{What: what, Detail: detail, Fix: fix, Info: true}, true
}

func fmtBytes(n uint64) string {
	if n >= 10<<30 {
		return fmt.Sprintf("%d GB", n>>30)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}

var vmDiskWatch struct {
	sync.Mutex
	busy      bool
	lastTidy  time.Time
	lastCheck time.Time
}

// vmDisks is what the probe reports of the VM's disk: the last reading.
// A stale one is read again in the background while the VM runs, and a
// short one starts a pass in the VM (at most every vmPressureTidyEvery).
// The probe never waits for either.
func vmDisks() []model.VMDisk {
	d, ok := loadVMDisk()
	vmDiskWatch.Lock()
	defer vmDiskWatch.Unlock()
	if vmDiskWatch.busy {
		return vmDiskList(d, ok)
	}
	stale := !ok || time.Since(d.At) > vmDiskStale
	pressure := ok && vmDiskShort(d) && time.Since(vmDiskWatch.lastTidy) > vmPressureTidyEvery
	if (stale && time.Since(vmDiskWatch.lastCheck) > vmDiskStale) || pressure {
		vmDiskWatch.busy = true
		vmDiskWatch.lastCheck = time.Now()
		if pressure {
			vmDiskWatch.lastTidy = time.Now()
		}
		go func() {
			defer func() {
				vmDiskWatch.Lock()
				vmDiskWatch.busy = false
				vmDiskWatch.Unlock()
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Minute)
			defer cancel()
			if pressure {
				vmPressureTidy(ctx)
				return
			}
			if free, size, err := vmDiskRead(ctx); err == nil {
				saveVMDisk(free, size)
			}
		}()
	}
	return vmDiskList(d, ok)
}

// vmPressureTidy runs a pass, the VM's included, when its disk is short;
// tests replace it.
var vmPressureTidy = func(ctx context.Context) {
	reportTidy(ctx, tidyMachineName(), tidyDisks(ctx, os.Stderr, false))
}

// vmDiskRead reads the VM's disk now; tests replace it.
var vmDiskRead = readVMDiskNow

func vmDiskList(d model.VMDisk, ok bool) []model.VMDisk {
	if !ok {
		return nil
	}
	if g, growing := loadVMDiskGrowing(); growing {
		d.GrowFromGB, d.GrowToGB = g.From, g.To
	}
	return []model.VMDisk{d}
}

// vmDiskNotes are the probe's notes on the VM's disk.
func vmDiskNotes(disks []model.VMDisk) []model.ReadyItem {
	var out []model.ReadyItem
	for _, d := range disks {
		if it, ok := vmDiskNote(d, vmDiskGrowPlan(d)); ok {
			out = append(out, it)
		}
	}
	return out
}
