package coord

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/model"
	"takt.now/takt/internal/power"
)

// TestDashboardMobileNoHorizontalOverflow renders the dashboard in headless
// Chromium at phone and desktop widths, in both themes and both views, and
// checks that nothing overflows sideways and that the dashboard shows:
//   - each machine's controls in one order: Auto-sleep (Wake before it while
//     asleep), Interactive, then the ⋯ menu button; a dashed Auto-sleep where
//     the person can fix what stops it, which opens a card with each fix,
//     Copy and Check again; no Auto-sleep at all where nothing can make it
//     sleep and wake (the coordinator's machine, a VM, a Mac with no built-in
//     Ethernet), only a quiet line in its ⋯ menu that says why;
//     a machine not used says "jobs off" on its row, never "stopped since";
//     a cloud VM shows no Interactive setup note
//   - the ⋯ menu under the machine's head: Run jobs here, Containers, and
//     only the VM settings the machine can have, as toggles
//     where the machine can't have them; a toggle asks the coordinator,
//     Escape and a click outside close it
//   - the stats strip's CPU as usage and "load", memory as "% · free" and
//     "pressure", with an agent session stalled at its own cap named
//     beside it, without reservations, and a Stats toggle without a glyph
//   - one way to show a job in running rows, the queue and the event log:
//     priority, name, the harness's short name and project, its size, time
//     and its features as pills; a click (or Enter) opens its details with
//     the command, the session, the full wait reason or the exit
//   - in the compact view a row per online machine with its jobs right under
//     it, the asleep and offline machines one line each
//   - machine events in the event log, with an X that dismisses them and,
//     when retryable, Retry now
//
// Set TAKT_DASHBOARD_SHOTS to a directory to also save screenshots.
func TestDashboardMobileNoHorizontalOverflow(t *testing.T) {
	chromeBin := ""
	for _, b := range []string{"chromium", "google-chrome", "chromium-browser"} {
		if p, err := exec.LookPath(b); err == nil {
			chromeBin = p
			break
		}
	}
	if chromeBin == "" {
		t.Skip("headless chromium not installed")
	}

	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	windowsOn := true
	// A GPU machine with telemetry, auto-sleep on and several small jobs.
	gpuBox := model.Machine{
		Name: "gpu-box", Hostname: "gpu-box", OS: "linux", Arch: "amd64",
		Cores: 12, CPUUsePct: 90, Load1: 5.4, MemTotalMB: 32768, MemAvailMB: 24000, MemPSI: 0.1, FreeDiskGB: 400, Online: true,
		Docker: &model.DockerEngine{Platform: "linux/amd64", CPUs: 12, MemMB: 31736, Compose: true},
		Power:  &power.Info{Wakeable: true, CanSuspend: true, MAC: "30:c5:99:a8:ed:44", Broadcast: "192.168.1.255"}, AutoSleep: true,
		WindowsVMs: &windowsOn, // a KVM host with Windows VMs on: its menu shows them pressed
		// An agent session stalled at its own 12G cap, and a job waiting
		// for memory: each says so on its own row, never in the strip.
		SessionsAtCap: []model.SessionPressure{{Agent: "claude", Project: "webapp", MemMB: 12800, CapMB: 12288, PSIFull: 98.2, Scope: "takt-agent-claude-4242.scope",
			Procs: []model.SessionProc{{PID: 600, MemMB: 3222, Command: "ruby bin/minitest-queue"}, {PID: 601, MemMB: 2832, Command: "ruby worker"}}}},
		JobsMemPSI: map[string]float64{"20261129-033000-gpu-a": 33},
		// Two cards: the NVIDIA module as before, and an AMD one with its
		// capabilities as tags (Polaris: no rocm).
		GPUs: []model.GPU{
			{Vendor: "nvidia", Driver: "nvidia", Model: "NVIDIA GeForce RTX 3090", MemMB: 24576, MemUsedMB: 1200, UtilPct: 35, TempC: 52, Caps: []string{"cuda", "nvenc", "vulkan", "opengl"}},
			{Vendor: "amd", Driver: "amdgpu", Model: "AMD Radeon RX 570", Target: "gfx803", MemMB: 4096, MemUsedMB: 940, UtilPct: 12, TempC: 48, PowerW: 35, Caps: []string{"vaapi", "vulkan", "opengl"}},
		},
		Features: []string{"linux", "amd64", "kvm", "docker", "cuda", "nvenc", "vaapi", "vulkan", "opengl"},
		Telemetry: &model.MachineTelemetry{
			CPUUserPct: 34, CPUSysPct: 8, PerCorePct: []float64{50, 40, 30, 60, 20, 80, 10, 45, 55, 25, 35, 70},
			Load1: 5.4, Load5: 4.1, Load15: 3.2, UptimeSec: 18400, MemAppsMB: 7200, MemCachedMB: 4100,
			SwapTotalMB: 8192, SwapUsedMB: 1024, DiskTotalGB: 1000, DiskReadBPS: 2048000, DiskWriteBPS: 1024000,
			NetRxBPS: 512000, NetTxBPS: 128000,
			Sensors: []model.SensorReading{{Name: "CPU Tctl", Kind: "temp", Value: 64.5, Unit: "°C"}},
			TopCPU:  []model.ProcStat{{Name: "ruby", Count: 12, CPUPct: 28.4, MemMB: 4200}},
		},
	}
	_ = c.store.UpsertMachine(gpuBox)
	c.recordTelemetry(gpuBox)

	now := time.Now()
	// An offline Mac whose last figures are an hour old.
	builder := model.Machine{
		Name: "mac-builder", Hostname: "mac-builder", OS: "darwin", Arch: "arm64",
		Cores: 10, CPUUsePct: 50, MemTotalMB: 16384, MemAvailMB: 7500, FreeDiskGB: 120,
		Online: false, OfflineSince: now.Add(-50 * time.Minute), LastProbeAt: now.Add(-10 * time.Second),
	}
	_ = c.store.UpsertMachine(builder)
	c.recordTelemetry(builder)

	// A second Mac still downloading its images: yellow, with progress, and
	// the Xcode image as a note that holds only its own jobs.
	studio := model.Machine{
		Name: "mac-studio", OS: "darwin", Arch: "arm64", Cores: 12, MemTotalMB: 32768, MemAvailMB: 28000,
		// Auto-sleep on, yet Takt can't sleep it: a warning, Can't auto-sleep.
		Online: true, LastProbeAt: now, AutoSleep: true,
		// Its Linux VM's disk is nearly full: the row says so.
		VMDisks: []model.VMDisk{{Name: "Linux VM", FreeBytes: 3 << 30, SizeBytes: 108 << 30, At: now}},
		Power:   &power.Info{CanSuspend: true, Reason: "it reaches the LAN through a USB adapter", Fix: "plug the cable into the built-in port"},
		Readiness: []model.ReadyItem{
			{What: "macOS image", Detail: "downloading 45% of 27.1 GB", Percent: 45, Blocking: true},
			{What: "macOS Xcode image", Detail: "waiting to download"},
		},
	}
	_ = c.store.UpsertMachine(studio)
	// A Linux laptop whose Docker isn't usable yet: yellow, with the fix. It
	// has a battery, so Interactive mode is on.
	laptop := model.Machine{
		Name: "laptop", OS: "linux", Arch: "amd64", Cores: 24, MemTotalMB: 31180, MemAvailMB: 26000, Laptop: true,
		Online: true, LastProbeAt: now, Power: &power.Info{Wakeable: true, CanSuspend: true},
		Readiness: []model.ReadyItem{{What: "Docker", Detail: "not running", Fix: "sudo systemctl enable --now docker", Blocking: true}},
		// An iGPU: shared memory, no live figures, its capabilities instead.
		GPUs: []model.GPU{{Vendor: "intel", Driver: "xe", Model: "Intel Arc Graphics", Shared: true, Caps: []string{"vaapi", "vulkan", "opengl"}}},
	}
	_ = c.store.UpsertMachine(laptop)
	// A machine Takt put to sleep: grey, with Wake in its Sleep box.
	sleeper := model.Machine{
		Name: "nuc", OS: "linux", Arch: "amd64", Cores: 4, MemTotalMB: 16000, MemAvailMB: 12000,
		Online: false, AsleepSince: now.Add(-20 * time.Minute),
		Power: &power.Info{Wakeable: true, CanSuspend: true}, AutoSleep: true,
	}
	_ = c.store.UpsertMachine(sleeper)
	// A machine Takt just put to sleep, still connected for a few seconds:
	// it is going to sleep, not getting ready.
	dozing := model.Machine{
		Name: "dozing", OS: "linux", Arch: "amd64", Cores: 4, MemTotalMB: 16000, MemAvailMB: 12000,
		Online: true, LastProbeAt: now, AsleepSince: now.Add(-10 * time.Second),
		Power: &power.Info{Wakeable: true, CanSuspend: true}, AutoSleep: true,
	}
	_ = c.store.UpsertMachine(dozing)
	// A FileVault Mac that shut down: off, or at its login, which Takt can't
	// tell apart, so it says off and asks nobody for anything.
	air := model.Machine{
		Name: "macbook-air", OS: "darwin", Arch: "arm64", Cores: 8, MemTotalMB: 16384, MemAvailMB: 12000,
		Online: false, FileVault: true, ShutDownAt: now.Add(-3 * time.Hour), OfflineSince: now.Add(-3 * time.Hour),
	}
	_ = c.store.UpsertMachine(air)
	// A workstation someone stopped using: it runs nothing. It can't
	// auto-sleep for two reasons, each with its fix.
	thinkpad := model.Machine{
		Name: "thinkpad", OS: "linux", Arch: "amd64", Cores: 16, MemTotalMB: 32768, MemAvailMB: 20000,
		Online: true, LastProbeAt: now, PausedSince: now.Add(-25 * time.Minute),
		Power: &power.Info{Iface: "enp3s0", MAC: "8c:16:45:aa:bb:cc",
			Reason: "Wake-on-LAN is off on enp3s0", Fix: "sudo nmcli connection modify \"Wired connection 1\" 802-3-ethernet.wake-on-lan magic\nsudo ethtool -s enp3s0 wol g",
			SuspendFix: power.PolkitSuspendRule("dev")},
	}
	_ = c.store.UpsertMachine(thinkpad)
	// A cloud VM that joined not used: nobody sits at it and no magic
	// packet wakes it, so it gets none of the desktop advice.
	_ = c.store.UpsertMachine(model.Machine{
		Name: "vps", OS: "linux", Arch: "amd64", Cores: 2, MemTotalMB: 3789, MemAvailMB: 3300, PausedSince: now.Add(-5 * time.Minute),
		Online: true, LastProbeAt: now, Headless: true, Features: []string{"linux", "amd64", "docker"},
		Docker: &model.DockerEngine{Platform: "linux/amd64", CPUs: 2, MemMB: 3789, Compose: true},
		Power:  &power.Info{Virtual: "kvm", Reason: power.CloudVMReason},
	})
	// A MacBook with no built-in Ethernet: nothing makes it sleep and wake,
	// so it has no Auto-sleep at all.
	_ = c.store.UpsertMachine(model.Machine{
		Name: "macbook-pro", OS: "darwin", Arch: "arm64", Cores: 12, MemTotalMB: 36864, MemAvailMB: 30000, Laptop: true,
		Online: true, LastProbeAt: now,
		Power: &power.Info{CanSuspend: true, Unfixable: power.NoBuiltInEthernet,
			Reason: "this Mac has no built-in Ethernet port, and a Mac wakes over the network only through one, never over Wi-Fi or a USB adapter"},
	})
	// The longest header tags a machine gets, which must wrap inside its
	// card at phone widths: asleep since yesterday after three wakes it
	// didn't come back from, offline for days and not used, and a 24
	// character name that needs setup.
	yesterday := time.Date(now.Year(), now.Month(), now.Day()-1, 23, 14, 0, 0, time.Local)
	_ = c.store.UpsertMachine(model.Machine{
		Name: "zenbook-windows", OS: "windows", Arch: "amd64", Cores: 16, MemTotalMB: 32768, MemAvailMB: 24000, Laptop: true,
		Online: false, AsleepSince: yesterday, WakeFailures: 3, AutoSleep: true,
		Power: &power.Info{Wakeable: true, CanSuspend: true},
	})
	_ = c.store.UpsertMachine(model.Machine{
		Name: "workstation-old", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384, MemAvailMB: 12000,
		Online: false, OfflineSince: time.Date(now.Year()-1, time.November, 30, 23, 50, 0, 0, time.Local),
		PausedSince: time.Date(now.Year()-1, time.November, 30, 23, 40, 0, 0, time.Local),
	})
	_ = c.store.UpsertMachine(model.Machine{
		Name: "render-node-basement-gpu", OS: "windows", Arch: "amd64", Cores: 32, MemTotalMB: 65536, MemAvailMB: 60000,
		Online: true, LastProbeAt: now, Power: &power.Info{Wakeable: true, CanSuspend: true}, AutoSleep: true,
		Readiness: []model.ReadyItem{{What: "Docker", Detail: "not installed", Fix: "winget install Docker.DockerDesktop", Blocking: true}},
	})

	_ = c.store.SaveJob(model.Job{
		ID: "20261129-033000-run1", Project: "webapp", Kind: "Web app: system tests, shard 1/2",
		Command:     "script/takt-ci shard-system 0 2 --extra-very-long-command-argument-that-must-not-overflow-viewport",
		RequestedBy: "Claude Code (w1:pBV)", WorkDir: "/home/dev/Work/webapp",
		Priority: model.PriorityShip, State: model.StateRunning, Machine: "tower",
		Needs: model.Needs{Cores: 4, MemMB: 8192, Features: []string{"browser"}}, CreatedAt: now.Add(-2 * time.Minute), StartedAt: now.Add(-2 * time.Minute),
	})
	// Several small jobs on one machine: under the old card layout these were too narrow to read.
	small := []struct {
		id, project, kind, who string
		prio                   model.Priority
		cores, mem             int
		container              bool
	}{
		{"gpu-a", "webapp", "Web app: system tests, shard 2/2", "Claude Code (w1:pBV)", model.PriorityCheck, 4, 9216, true},
		{"gpu-b", "takt", "takt: dashboard go test ./internal/coord", "Claude Code (w3:xQ2)", model.PriorityCheck, 2, 2048, false},
		{"gpu-c", "llmlib", "llmlib: record cassettes", "Codex", model.PriorityExplore, 1, 1024, false},
		{"gpu-d", "films", "launch film: flicker check", "Antigravity", model.PriorityIdle, 1, 768, false},
		{"gpu-e", "shop", "Shop: rubocop", "Claude Code (w2:aZ9)", model.PriorityShip, 2, 1536, true},
	}
	for i, s := range small {
		j := model.Job{
			ID: "20261129-033000-" + s.id, Project: s.project, Kind: s.kind, RequestedBy: s.who,
			Command: "script/takt-ci " + s.id,
			WorkDir: "/home/dev/Code/" + s.project, SnapshotRef: "refs/takt/snap-" + s.id,
			Priority: s.prio, State: model.StateRunning, Machine: "gpu-box",
			Needs:     model.Needs{Cores: s.cores, MemMB: s.mem},
			CreatedAt: now.Add(-time.Duration(i+1) * time.Minute), StartedAt: now.Add(-time.Duration(i+1) * 47 * time.Second),
		}
		if s.container {
			j.Container = &model.Container{Source: "Dockerfile"}
		}
		if s.id == "gpu-b" {
			// What the machine's lane already says: the machine, its OS and arch.
			j.Needs.Features = []string{"on:gpu-box", "amd64", "linux"}
		}
		_ = c.store.SaveJob(j)
	}
	_ = c.store.SaveJob(model.Job{
		ID: "20261129-033000-q1", Project: "webapp", Kind: "Web app: unit tests, shard 2/2",
		Command: "script/takt-ci shard-unit 1 2", RequestedBy: "Antigravity", Priority: model.PriorityCheck,
		State: model.StateQueued, Needs: model.Needs{Cores: 4, MemMB: 4096, Features: []string{"vaapi"}}, CreatedAt: now.Add(-30 * time.Second),
	})
	// The coordinator's machine is full like gpu-box: container jobs that
	// fit neither wait for the same room, which the queue says once.
	_ = c.store.UpsertMachine(model.Machine{Name: "tower", Hostname: "tower", Coordinator: true, OS: "linux", Arch: "amd64",
		Online: true, Cores: 4, CPUUsePct: 90, MemTotalMB: 16384, MemAvailMB: 12000, Features: []string{"linux"},
		Docker: &model.DockerEngine{Platform: "linux/amd64", CPUs: 4, MemMB: 16384}})
	shared := []struct {
		id, kind, who, dir, project string
		cores, mem                  int
	}{
		{"q-s1", "takt: queue cleanup check", "Claude Code (w1:pBZ)", "/home/dev/Code/takt/.claude/worktrees/agent-ad884088a6a325bee", "takt", 8, 12288},
		{"q-s2", "Web app: system tests, shard 1/4", "Codex", "/home/dev/Work/webapp", "webapp", 6, 8192},
		{"q-s3", "llmlib: full suite (all providers)", "Claude Code (w2:aZ9)", "/home/dev/Code/llmlib", "llmlib", 8, 6144},
	}
	for i, s := range shared {
		_ = c.store.SaveJob(model.Job{
			ID: "20261129-033000-" + s.id, Project: s.project, Kind: s.kind, RequestedBy: s.who, WorkDir: s.dir,
			Command: "script/check", SnapshotRef: "refs/takt/snap-" + s.id, Container: &model.Container{Source: "Dockerfile"},
			Priority: model.PriorityCheck, State: model.StateQueued, Needs: model.Needs{Cores: s.cores, MemMB: s.mem},
			CreatedAt: now.Add(-time.Duration(7+i) * time.Minute),
		})
	}
	// Jobs of projects with no image, which Takt made --here: they can run
	// only on the coordinator's machine, and the queue says so once.
	for i, p := range []string{"shop", "blog", "shop"} {
		_ = c.store.SaveJob(model.Job{
			ID: fmt.Sprintf("20261129-033000-q-noimage%d", i), Project: p, Kind: p + ": tests", RequestedBy: "Codex",
			Command: "bin/rails test", WorkDir: "/home/dev/Code/" + p, Here: true, NoImage: true,
			Priority: model.PriorityCheck, State: model.StateQueued,
			Needs: model.Needs{Cores: 4, MemMB: 4096, Features: []string{"on:tower"}}, CreatedAt: now.Add(-time.Duration(4+i) * time.Minute),
		})
	}
	// A job only zenbook-windows can run, which Takt gave up waking: the
	// needs-you list asks for it. With nothing waiting for it, it stays off
	// that list, as a machine turned off on purpose.
	_ = c.store.SaveJob(model.Job{
		ID: "20261129-033000-q-zenwin", Project: "desktop", Kind: "desktop: Windows tests", RequestedBy: "Codex",
		Command: "script/test.ps1", WorkDir: "/home/dev/Code/desktop", Here: true,
		Priority: model.PriorityCheck, State: model.StateQueued,
		Needs: model.Needs{Cores: 4, MemMB: 4096, Features: []string{"on:zenbook-windows"}}, CreatedAt: now.Add(-2 * time.Minute),
	})
	// Takt's canary, pinned to gpu-box by the operator.
	_ = c.store.SaveJob(model.Job{
		ID: "20261129-033000-q-canary", Project: "takt", Kind: "takt: deploy canary", RequestedBy: "takt deploy",
		Command: "takt canary-job", SnapshotRef: "refs/takt/snap-canary", Container: &model.Container{Source: "Dockerfile"},
		Priority: model.PriorityShip, State: model.StateQueued, PinMachine: "gpu-box",
		Needs: model.Needs{Cores: 6, MemMB: 4096, Features: []string{"on:gpu-box"}}, CreatedAt: now.Add(-3 * time.Minute),
	})
	_ = c.store.SaveJob(model.Job{
		ID: "20261129-033000-done1", Project: "webapp", Kind: "Web app: lint & security",
		Command: "script/takt-ci lint --very-long-flag-value-to-test-truncation", RequestedBy: "Codex",
		Priority: model.PriorityCheck, State: model.StateFailed, ExitCode: 1, Reason: "exit 1", Machine: "gpu-box", PeakMemMB: 2800, AvgCPUCores: 3.4,
		Needs: model.Needs{Cores: 4, MemMB: 4096, Features: []string{"cuda"}}, CreatedAt: now.Add(-5 * time.Minute), StartedAt: now.Add(-5 * time.Minute), EndedAt: now.Add(-1 * time.Minute),
	})

	mux := http.NewServeMux()
	// Status as the coordinator says it, plus a machine event (a background
	// failure), which the event log shows with an X.
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		st, err := c.Status()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		raw, _ := json.Marshal(st)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		out["events"] = []map[string]any{{"id": "ev1", "machine": "gpu-box", "text": "Windows image download failed: connection reset; it tries again at 14:20", "at": now.Add(-30 * time.Second), "retryable": true}}
		// Two machines asking to join through the installer.
		out["pairs"] = []map[string]any{{"code": "K7P-4QX", "machine": "studio-2", "os": "darwin", "from": "192.168.1.40", "at": now.Add(-time.Minute)},
			{"code": "9TQ-2MD", "machine": "cloud-box", "os": "linux", "at": now.Add(-2 * time.Minute)}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	// Serve the dashboard inside an iframe of the asked width, with a script that
	// measures it once it has rendered and writes the result into the DOM.
	mux.HandleFunc("/measure", func(w http.ResponseWriter, r *http.Request) {
		width := r.URL.Query().Get("w")
		if width == "" {
			width = "390"
		}
		theme := r.URL.Query().Get("theme")
		view := r.URL.Query().Get("view")
		src := fmt.Sprintf("/?theme=%s&view=%s&expand=local,gpu-box&log=open&nosse=1&power=thinkpad,vps&menu=gpu-box", theme, view)
		html := fmt.Sprintf(`<!doctype html><html><body style="margin:0"><iframe id="f" src="%s" style="width:%spx;height:900px;border:0"></iframe><script>
document.getElementById('f').addEventListener('load', () => {
  setTimeout(async () => {
    const fw = document.getElementById('f').contentWindow;
    const fd = fw.document;
    const shown = (el) => !!el && el.getClientRects().length > 0;
    const text = (el) => el ? el.textContent.replace(/\s+/g, ' ').trim() : 'missing';
    const clipped = [];
    fd.querySelectorAll('.jrow-name, .jrow-who, .jsize, .pill').forEach(el => {
      if (shown(el) && !el.closest('.q-line') && el.scrollWidth > el.clientWidth + 1) clipped.push(el.textContent.trim());
    });
    const compact = fd.getElementById('compact');
    const isCompact = shown(compact);
    // Where a machine's head is in this view.
    const head = (n) => isCompact
      ? (compact.querySelector('.c-mrow[data-machine="' + n + '"] .c-id') || compact.querySelector('.c-away-item[data-machine="' + n + '"]'))
      : fd.querySelector('.lane[data-machine="' + n + '"] .lane-head');
    const scope = (n) => isCompact
      ? (compact.querySelector('.c-mrow[data-machine="' + n + '"]') || compact.querySelector('.c-away-item[data-machine="' + n + '"]'))
      : fd.querySelector('.lane[data-machine="' + n + '"]');
    const filled = (b) => { const bg = fw.getComputedStyle(b).backgroundColor; return !(bg === 'transparent' || bg === 'rgba(0, 0, 0, 0)'); };
    const toggle = (h, attr, name, label, on) => {
      const t = h && h.querySelector('[' + attr + '="' + name + '"]');
      return shown(t) && t.textContent === label && t.getAttribute('aria-pressed') === String(on) && filled(t) === on;
    };
    // The controls in their order: the Sleep and Auto box, Interactive, Use.
    const ctlOrder = (h) => {
      const ctls = h && h.querySelector('.ctls');
      return ctls ? [...ctls.children].map(el => el.classList.contains('sleep-box') ? 'box(' + [...el.children].map(b => b.textContent).join('|') + ')' : el.textContent).join(',') : 'missing';
    };
    // No visible element may reach past the viewport's right edge, nor past
    // the card it sits in (a machine's lane or row, a card, a job row). What
    // an ancestor inside the card clips on purpose (a job name cut short) is
    // left to the clipped check above.
    const outside = [];
    const cards = '.lane, .c-mrow, .c-away-item, .c-away, .power-card, .m-menu, .ready-item, .jrow, .q-item, .q-line, .q-room, .log-row, .ev-row';
    const label = (el) => (typeof el.className === 'string' && el.className ? el.className : el.tagName.toLowerCase()) + ': ' + el.textContent.replace(/\s+/g, ' ').trim().slice(0, 50);
    const clipsBetween = (el, card) => {
      for (let a = el.parentElement; a && a !== card; a = a.parentElement) if (fw.getComputedStyle(a).overflowX !== 'visible') return true;
      return false;
    };
    fd.querySelectorAll('.wrap *').forEach(el => {
      const r = el.getBoundingClientRect();
      if (!shown(el) || !r.width) return;
      if (r.right > fw.innerWidth + 1) { outside.push('past the viewport: ' + label(el)); return; }
      const card = el.parentElement && el.parentElement.closest(cards);
      if (card && r.right > card.getBoundingClientRect().right + 1 && !clipsBetween(el, card)) outside.push('past its ' + card.className.split(' ')[0] + ': ' + label(el));
    });
    // A machine's header row (name, OS, its state tags, its controls and its
    // ⋯ button) wraps onto more lines rather than cut anything short: every
    // element in it ends inside the row's card, its text whole.
    fd.querySelectorAll('.lane-head, .c-mrow > .c-id, .c-away-item').forEach(row => {
      if (!shown(row)) return;
      const card = row.closest('.lane, .c-mrow, .c-away-item');
      const right = Math.min(fw.innerWidth, card.getBoundingClientRect().right) + 1;
      [row, ...row.querySelectorAll('*')].forEach(el => {
        const r = el.getBoundingClientRect();
        if (!shown(el) || !r.width) return;
        if (r.right > right) outside.push('header past its card: ' + label(el));
        else if (el.clientWidth && el.scrollWidth > el.clientWidth + 1) outside.push('header cut short: ' + label(el));
      });
    });
    // The open Can't auto-sleep card: under the head, both problems in
    // plain words, each fix in a code block with Copy, and Check again.
    const cardOK = (root, h) => {
      const card = root && root.querySelector('.power-card');
      if (!shown(card) || !(h.compareDocumentPosition(card) & fw.Node.DOCUMENT_POSITION_FOLLOWING)) return false;
      const items = [...card.querySelectorAll('.pc-item')];
      const pres = items.map(i => i.querySelector('pre'));
      const btn = root.querySelector('.cant-sleep[data-power="thinkpad"]');
      return items.length === 2 && /can't wake it/.test(items[0].textContent) && /Wake-on-LAN is off on enp3s0\./.test(items[0].textContent)
        && /can't put it to sleep/.test(items[1].textContent) && /without a password/.test(items[1].textContent)
        && pres.every(shown) && /nmcli connection modify/.test(pres[0].textContent) && /polkit\.addRule/.test(pres[1].textContent)
        && /Run this on thinkpad:/.test(items[0].textContent)
        && card.querySelectorAll('.pc-copy').length === 2 && [...card.querySelectorAll('.pc-copy')].every(b => shown(b) && b.textContent === 'Copy')
        && shown(card.querySelector('[data-check-again="thinkpad"]')) && card.querySelector('[data-check-again="thinkpad"]').textContent === 'Check again'
        && !!btn && btn.getAttribute('aria-expanded') === 'true';
    };
    const runRow = (id) => (isCompact ? compact : fd.getElementById('lanes')).querySelector('.jrow[data-job-id="20261129-033000-' + id + '"]');
    const pills = (row) => row ? [...row.querySelectorAll('.jrow-main .pill, .q-line-main .pill')].map(p => p.textContent).join(',') : 'missing';
    const gpuStats = fd.querySelector('.lane[data-machine="gpu-box"] .lane-stats');
    const res = {
      innerWidth: fw.innerWidth, scrollWidth: fd.documentElement.scrollWidth, clipped, outside,
      viewBtn: fd.getElementById('view-btn').textContent,
      compactShown: isCompact, lanesShown: shown(fd.getElementById('lanes')), queueShown: shown(fd.querySelector('.queue-col')),
      ctls: {
        gpu: ctlOrder(head('gpu-box')), laptop: ctlOrder(head('laptop')), local: ctlOrder(head('tower')),
        studio: ctlOrder(head('mac-studio')), nuc: ctlOrder(head('nuc')), thinkpad: ctlOrder(head('thinkpad')),
        builder: ctlOrder(head('mac-builder')), vps: ctlOrder(head('vps')), mbp: ctlOrder(head('macbook-pro')),
      },
      togglesOK: toggle(head('gpu-box'), 'data-autosleep', 'gpu-box', 'Auto-sleep', true) && toggle(head('laptop'), 'data-autosleep', 'laptop', 'Auto-sleep', false)
        && toggle(head('laptop'), 'data-interactive', 'laptop', 'Interactive', true) && toggle(head('gpu-box'), 'data-interactive', 'gpu-box', 'Interactive', false),
      cantOK: (() => { const b = head('mac-studio') && head('mac-studio').querySelector('.cant-sleep'); return shown(b) && fw.getComputedStyle(b).borderStyle === 'dashed' && b.getAttribute('aria-expanded') === 'false' && /is on, but can't work yet/.test(b.title) && !scope('mac-studio').querySelector('.power-card'); })(),
      // With auto-sleep off, as on a machine that just joined, the same
      // dashed Auto-sleep says what stops it and that jobs run either way.
      quietOK: (() => { const b = head('thinkpad') && head('thinkpad').querySelector('.cant-sleep'); return shown(b) && b.textContent === 'Auto-sleep' && /runs jobs either way/.test(b.title) && /can't wake it/.test(b.title); })(),
      pausedOK: (() => {
        const s = scope('thinkpad');
        return !!s && !!s.querySelector('.dot.paused') && !/stopped since|not used/.test(s.textContent) && s.querySelectorAll('.jrow').length === 0;
      })(),
      keepOK: !!scope('laptop') && !!scope('laptop').querySelector('.strip .keep') && !scope('gpu-box').querySelector('.strip .keep'),
      powerOK: cardOK(scope('thinkpad'), head('thinkpad')),
      vmDiskOK: (() => {
        const tag = head('mac-studio') && head('mac-studio').querySelector('.vm-disk-tag');
        return shown(tag) && tag.textContent === 'Linux VM 2%% free' && !head('gpu-box').querySelector('.vm-disk-tag');
      })(),
      // Nothing makes a cloud VM sleep and wake: no Auto-sleep and no card,
      // even asked for one (power=vps).
      vmOK: (() => {
        const s = scope('vps');
        return !!s && !s.querySelector('.power-card') && !head('vps').querySelector('.cant-sleep, [data-autosleep]')
          && !/setup-interactive/.test(s.textContent);
      })(),
      stats: gpuStats ? text(gpuStats) : 'missing',
      // A card: its CPU and memory bars with plain labels, its live figures
      // always, and their history behind its History button.
      card: (() => {
        const lane = (n) => fd.querySelector('.lane[data-machine="' + n + '"]');
        const btn = (n) => lane(n) && lane(n).querySelector('.lane-head .stats-btn');
        const lbls = (n) => lane(n) ? [...lane(n).querySelectorAll('.alloc .alloc-lbl')].map(e => e.textContent).join(',') : 'missing';
        return { gpuBtn: btn('gpu-box') ? btn('gpu-box').textContent : 'missing', laptopBtn: btn('laptop') ? btn('laptop').textContent : 'missing',
          dozingLine: lane('dozing') ? text(lane('dozing').querySelector('.tl-empty')) : 'missing', laptopStats: shown(lane('laptop') && lane('laptop').querySelector('.lane-stats')), statsFirst: !!lane('laptop') && !!(lane('laptop').querySelector('.lane-stats').compareDocumentPosition(lane('laptop').querySelector('.alloc')) & Node.DOCUMENT_POSITION_FOLLOWING), laptopDrawer: shown(lane('laptop') && lane('laptop').querySelector('.oma-drawer')), gpuLbls: lbls('gpu-box'),
          stacked: fd.querySelectorAll('.oma-stack').length, gpuCap: lane('gpu-box') ? text(lane('gpu-box').querySelector('.alloc')) : 'missing' };
      })(),
      statesOK: !!scope('mac-studio').querySelector('.dot.warn') && /45%%/.test(scope('mac-studio').textContent)
        && /needs setup|Docker/.test(scope('laptop').textContent)
        && !!scope('nuc').querySelector('.dot.asleep')
        && !!scope('mac-builder').querySelector('.dot.offline') && /offline since/.test(scope('mac-builder').textContent)
        && !!scope('macbook-air').querySelector('.dot.offline') && /off since/.test(scope('macbook-air').textContent) && !/login/.test(scope('macbook-air').textContent),
      longHeads: ['zenbook-windows', 'workstation-old', 'render-node-basement-gpu'].map(n => text(head(n))),
      gpuRows: scope('gpu-box') ? scope('gpu-box').querySelectorAll('.jrow:not(.session)').length : 0,
      session: (() => {
        const r = scope('gpu-box') && scope('gpu-box').querySelector('.jrow.session');
        if (!r) return 'missing';
        const details = text(r.querySelector('.jdetails')); // shown once clicked; its text is there either way
        return text(r.querySelector('.jrow-main')) + ' | ' + text(r.querySelector('.jrow-meta')) + ' | ' + details;
      })(),
      stall: (() => { const r = runRow('gpu-a'); return r ? text(r.querySelector('.jrow-meta')) : 'missing'; })(),
      gpuSegs: scope('gpu-box') ? scope('gpu-box').querySelectorAll('.seg').length : 0,
      localRows: scope('tower') ? scope('tower').querySelectorAll('.jrow').length : 0,
      runningLists: [...fd.querySelectorAll('.c-head')].filter(shown).length,
      run1: (() => { const r = runRow('run1'); return r ? { who: text(r.querySelector('.jrow-who')), pills: pills(r), meta: [...r.querySelector('.jrow-meta').children].map(e => e.textContent.trim()).join(' ') } : null; })(),
      gpuBPills: pills(runRow('gpu-b')),
      // In the compact view, the machines whose bars or count aren't on the
      // name's row, or whose state and controls overlap: those may wrap
      // under the name when its column is too narrow, never cut short.
      offRow: !isCompact ? [] : [...compact.querySelectorAll('.c-mrow')].filter(r => {
        const mid = (el) => { const b = el.getBoundingClientRect(); return (b.top + b.bottom) / 2; };
        const name = mid(r.querySelector('.c-name'));
        const right = r.getBoundingClientRect().right + 1;
        return [...r.querySelectorAll(':scope > .c-bar, :scope > .c-count')].some(el => shown(el) && Math.abs(mid(el) - name) > 8)
          || [...r.querySelectorAll(':scope > *')].some(el => shown(el) && el.getBoundingClientRect().right > right)
          || [...r.querySelectorAll(':scope > .c-id > *')].some((el, i, all) => i > 0 && Math.abs(mid(el) - mid(all[i - 1])) <= 8 && el.getBoundingClientRect().left < all[i - 1].getBoundingClientRect().right - 1);
      }).map(r => r.getAttribute('data-machine')),
      staleOK:!fd.querySelector('.lane[data-machine="mac-builder"] .lane-stats') || fd.querySelector('.lane[data-machine="mac-builder"] .lane-stats').textContent.trim() === '',
    };
    // Hovering a segment highlights its row only.
    const seg = scope('gpu-box') && scope('gpu-box').querySelector('.strip .seg');
    if (seg) {
      seg.dispatchEvent(new fw.MouseEvent('mouseover', { bubbles: true }));
      const id = seg.getAttribute('data-job-id');
      res.hoverOK = !!scope('gpu-box').querySelector('.jrow.hl[data-job-id="' + id + '"]') && scope('gpu-box').querySelectorAll('.jrow.hl').length === 1;
      seg.dispatchEvent(new fw.MouseEvent('mouseleave', { bubbles: true }));
    }
    // A machine's menu: gpu-box's is open (menu=gpu-box), under its head:
    // Run jobs here, Containers, then what it runs, a Mac's VMs greyed with
    // why. thinkpad, not used, says so on its row.
    const click = () => new fw.MouseEvent('click', { bubbles: true });
    const menuOf = (n) => { const s = scope(n); return s ? [...s.querySelectorAll('.m-menu')].find(shown) : null; };
    const menuRows = (mm) => mm ? [...mm.querySelectorAll('.mm-row')].map(r => {
      const b = r.querySelector('button, .mm-info');
      const on = b.getAttribute('aria-pressed');
      return b.textContent + (b.disabled ? '(off: ' + r.querySelector('.mm-why').textContent + ')' : on === 'true' ? '(on)' : on === 'false' ? '(off)' : '');
    }).join(',') : 'missing';
    const menuBtnOf = (n) => head(n) && head(n).querySelector('[data-menu="' + n + '"]');
    const gm = menuOf('gpu-box');
    res.menu = {
      open: shown(gm) && menuBtnOf('gpu-box').getAttribute('aria-expanded') === 'true' && !!(menuBtnOf('gpu-box').compareDocumentPosition(gm) & fw.Node.DOCUMENT_POSITION_FOLLOWING),
      gpu: menuRows(gm),
      notUsed: (() => { const t = scope('thinkpad') && scope('thinkpad').querySelector('.paused-tag'); return shown(t) && t.textContent === 'jobs off'; })() && !scope('gpu-box').querySelector('.paused-tag'),
    };
    // Toggling Windows VMs asks the coordinator and says what it does;
    // Escape closes the menu and gives its button the focus back.
    if (gm) {
      let asked = '';
      fw.fetch = async (url, opts) => {
        asked = url + ' ' + opts.headers['X-Takt'] + ' ' + opts.body;
        return { ok: true, json: async () => ({ machine: 'gpu-box', capabilities: [{ key: 'windows_vms', label: 'Windows VMs', on: false }, { key: 'macos_vms', label: 'macOS VMs', why_not: 'only on a Mac' }] }) };
      };
      gm.querySelector('[data-cap="windows_vms"]').dispatchEvent(click());
      await new Promise(r => setTimeout(r, 40));
      const now = menuOf('gpu-box');
      res.menu.toggled = asked === '/api/capability 1 {"machine":"gpu-box","key":"windows_vms","on":false}' && !!now
        && now.querySelector('[data-cap="windows_vms"]').getAttribute('aria-pressed') === 'false' && /deleted/.test(now.querySelector('.mm-status').textContent);
      fd.dispatchEvent(new fw.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      res.menu.escape = !menuOf('gpu-box') && fd.activeElement === menuBtnOf('gpu-box') && menuBtnOf('gpu-box').getAttribute('aria-expanded') === 'false';
    }
    // A Mac's menu, opened by its button; a click outside closes it.
    if (menuBtnOf('mac-studio')) {
      menuBtnOf('mac-studio').dispatchEvent(click());
      res.menu.mac = menuRows(menuOf('mac-studio'));
      fd.body.dispatchEvent(click());
      res.menu.outside = !menuOf('mac-studio');
    }
    if (menuBtnOf('thinkpad')) {
      menuBtnOf('thinkpad').dispatchEvent(click());
      res.menu.thinkpad = menuRows(menuOf('thinkpad')).split(',')[0];
      fd.body.dispatchEvent(click());
    }
    // The queue: each job's wait in one sentence about the job, in the
    // text's colour; the jobs that wait for the same room counted on one
    // quiet line, with which machine is how full behind a click.
    const q = fd.getElementById('q-list');
    const qRow = (id) => q.querySelector('[data-job-id="20261129-033000-' + id + '"]');
    const rooms = [...q.querySelectorAll('.q-room')];
    const images = [...q.querySelectorAll('[data-job-id] .q-noimage')];
    const lines = [...q.querySelectorAll('.q-line')];
    res.queue = {
      rooms: rooms.length, roomText: text(rooms[0]), images: images.map(text),
      sharedOwnWhy: ['q-s1', 'q-s2', 'q-s3'].filter(id => qRow(id) && shown(qRow(id).querySelector('.q-why'))).length,
      sharedWhyText: ['q-s1'].map(id => qRow(id) && qRow(id).querySelector('.q-why') ? qRow(id).querySelector('.q-why').textContent : '').join(),
      canary: qRow('q-canary') ? qRow('q-canary').innerText.replace(/\s+/g, ' ') : 'missing',
      worktree: qRow('q-s1') ? qRow('q-s1').innerText.replace(/\s+/g, ' ') : 'missing',
      named: qRow('q-s3') ? qRow('q-s3').innerText : 'missing',
      q1Pills: pills(qRow('q1')),
      items: q.querySelectorAll('.q-item').length, lines: lines.length,
      tallLines: lines.filter(l => { const h = l.querySelector('.q-line-main'); return !h || h.getBoundingClientRect().height > 30; }).map(l => text(l)),
      cutWhy: [...q.querySelectorAll('.q-why')].filter(el => shown(el) && el.scrollWidth > el.clientWidth + 1).map(el => el.textContent),
      calm: [...q.querySelectorAll('.q-why')].every(el => fw.getComputedStyle(el).color === fw.getComputedStyle(fd.body).color)
        && rooms.every(el => { const bg = fw.getComputedStyle(el).backgroundColor; return bg === 'transparent' || bg === 'rgba(0, 0, 0, 0)'; }),
    };
    const roomBtn = rooms[0] && rooms[0].querySelector('.q-room-btn');
    if (roomBtn) {
      const closed = !rooms[0].querySelector('.q-room-parts') && roomBtn.getAttribute('aria-expanded') === 'false';
      roomBtn.dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      const parts = q.querySelector('.q-room-parts');
      res.queue.roomParts = closed && parts ? [...parts.children].map(li => li.textContent) : [];
      q.querySelector('.q-room-btn').dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      res.queue.roomClosed = !q.querySelector('.q-room-parts');
    }
    // The event log: the failed job with its pill, and the machine event.
    const log = fd.getElementById('log-list');
    const logJob = log.querySelector('.log-row[data-job-id="20261129-033000-done1"]');
    const ev = log.querySelector('.ev-row[data-event-id="ev1"]');
    res.log = {
      jobPills: pills(logJob), event: ev ? text(ev) : 'missing',
      order: [...log.children].map(el => el.getAttribute('data-event-id') || el.getAttribute('data-job-id')).join(','),
    };
    // Details: a click on a running row, Enter on a queue row, a click on a
    // log row. Clicks change what is shown, so they come after the checks above.
    const opened = (row) => row && row.classList.contains('expanded') && row.getAttribute('aria-expanded') === 'true' && shown(row.querySelector('.jdetails'));
    const r1 = runRow('run1');
    let d = { run: false, queue: false, log: false, closed: false };
    if (r1) {
      const hiddenBefore = !shown(r1.querySelector('.jdetails'));
      r1.dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      const again = runRow('run1');
      const dt = again.querySelector('.jdetails');
      d.run = hiddenBefore && opened(again) && /extra-very-long-command-argument/.test(dt.textContent) && /Claude Code, session w1:pBV/.test(dt.textContent)
        && /browser/.test(dt.textContent) && /measured when it ends/.test(dt.textContent) && /tower/.test(dt.textContent);
      again.dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      d.closed = !runRow('run1').classList.contains('expanded');
    }
    const qs1 = qRow('q-s1');
    if (qs1) {
      qs1.focus();
      qs1.dispatchEvent(new fw.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
      const dt = qs1.querySelector('.jdetails');
      d.queue = opened(qs1) && /cores free/.test(dt.textContent) && /Claude Code, session w1:pBZ/.test(dt.textContent) && /script\/check/.test(dt.textContent);
      qs1.dispatchEvent(new fw.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    }
    if (logJob) {
      logJob.dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      d.log = opened(logJob) && /failed · exit 1/.test(logJob.querySelector('.jdetails').textContent) && /peak 2\.7G/.test(logJob.querySelector('.jdetails').textContent);
      logJob.dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
    }
    res.details = d;
    // Open mac-studio's card, then check again after its fix took: the
    // card closes and the Auto toggle takes its place.
    let checkOK = false;
    if (scope('mac-studio')) {
      scope('mac-studio').querySelector('.cant-sleep').dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      const card = scope('mac-studio').querySelector('.power-card');
      const said = !!card && /USB adapter/.test(card.textContent) && scope('mac-studio').querySelector('.cant-sleep').getAttribute('aria-expanded') === 'true';
      let asked = '';
      fw.fetch = async (url, opts) => {
        asked = url + ' ' + opts.headers['X-Takt'] + ' ' + opts.body;
        return { ok: true, json: async () => ({ name: 'mac-studio', online: true, power: { wakeable: true, can_suspend: true }, sleep_why_not: '' }) };
      };
      card.querySelector('[data-check-again="mac-studio"]').dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      await new Promise(r => setTimeout(r, 60));
      const t = scope('mac-studio').querySelector('[data-autosleep="mac-studio"]');
      checkOK = said && asked === '/api/check-again 1 {"machine":"mac-studio"}' && !scope('mac-studio').querySelector('.power-card')
        && shown(t) && t.getAttribute('aria-pressed') === 'true'; // its auto-sleep was on all along
    }
    // A machine nothing can sleep and wake says why in its ⋯ menu, one
    // quiet line; one whose Auto-sleep works says nothing there.
    const menuNote = (name) => {
      const b = head(name) && head(name).querySelector('[data-menu]');
      if (!b) return 'no menu button';
      b.dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      const note = scope(name) && scope(name).querySelector('.m-menu .mm-note');
      const said = note && shown(note) ? note.textContent : '';
      fd.body.dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      return said;
    };
    res.noSleep = { mbp: menuNote('macbook-pro'), vps: menuNote('vps'), local: menuNote('tower'), gpu: menuNote('gpu-box') };
    // Copy puts the fix on the clipboard.
    let copyOK = false;
    if (scope('thinkpad') && scope('thinkpad').querySelector('.pc-copy')) {
      let clip = '';
      Object.defineProperty(fw.navigator, 'clipboard', { configurable: true, value: { writeText: async (t) => { clip = t; } } });
      scope('thinkpad').querySelectorAll('.pc-copy')[1].dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      await new Promise(r => setTimeout(r, 30));
      copyOK = /polkit\.addRule/.test(clip) && clip.startsWith('sudo tee') && scope('thinkpad').querySelectorAll('.pc-copy')[1].textContent === 'Copied';
    }
    // Retry now asks for it and says it works on it.
    let retryOK = false;
    const rb = log.querySelector('.ev-retry[data-retry="ev1"]');
    if (rb) {
      let asked = '';
      fw.fetch = async (url, opts) => { asked = url + ' ' + opts.headers['X-Takt']; return { ok: true, json: async () => ({}) }; };
      const label = rb.textContent;
      rb.dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      await new Promise(r => setTimeout(r, 30));
      const now = log.querySelector('.ev-retry[data-retry="ev1"]');
      retryOK = label === 'Retry now' && asked === '/api/events/ev1/retry 1' && !!now && now.disabled && now.textContent === 'Retrying…';
    }
    // The X dismisses the machine event.
    let dismissOK = false;
    const x = log.querySelector('.ev-x[data-dismiss="ev1"]');
    if (x) {
      let asked = '';
      fw.fetch = async (url, opts) => { asked = url + ' ' + opts.headers['X-Takt']; return { ok: true, json: async () => ({}) }; };
      x.dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
      await new Promise(r => setTimeout(r, 30));
      dismissOK = asked === '/api/events/ev1/dismiss 1' && !log.querySelector('.ev-row[data-event-id="ev1"]');
    }
    // What needs the person, under the header: each machine asking to
    // join with Approve and Deny, then each machine problem as a link to
    // the machine, where its fix is.
    const ny = fd.getElementById('needs-you');
    res.needs = {
      shown: shown(ny), underHeader: !!ny && ny.previousElementSibling === fd.querySelector('header'),
      items: ny ? [...ny.querySelectorAll('.ny-item')].map(text) : [],
      approve: ny ? [...ny.querySelectorAll('button[data-decision="approve"]')].map(b => b.dataset.pair).join(',') : '',
      // One item a line, the actions lined up in one column at the end.
      oneALine: !!ny && [...ny.querySelectorAll('.ny-say')].every((s, i, all) => i === 0 || s.getBoundingClientRect().top >= all[i - 1].getBoundingClientRect().bottom - 1),
      actsAligned: !!ny && new Set([...ny.querySelectorAll('.ny-act')].map(a => Math.round(a.getBoundingClientRect().left))).size === 1,
    };
    const nyLaptop = ny && [...ny.querySelectorAll('[data-goto]')].find(a => a.dataset.goto.split(',').includes('laptop'));
    if (nyLaptop) {
      nyLaptop.dispatchEvent(new fw.MouseEvent('click', { bubbles: true, cancelable: true }));
      const s = scope('laptop');
      res.needs.fix = !!s && s.classList.contains('ny-flash')
        && [...s.querySelectorAll('.ready-item')].some(r => shown(r) && /systemctl enable --now docker/.test(r.textContent));
    }
    Object.assign(res, { checkOK, copyOK, dismissOK, retryOK });
    const el = document.createElement('pre');
    el.id = 'overflow-result';
    el.textContent = JSON.stringify(res);
    document.body.appendChild(el);
  }, 450);
});
</script></body></html>`, src, width)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	})
	mux.Handle("/", c.WebHandler())
	mts := httptest.NewServer(mux)
	defer mts.Close()

	for _, view := range []string{"full", "compact"} {
		for _, width := range []int{360, 390, 412, 768, 1280} {
			for _, theme := range []string{"light", "dark"} {
				measure(t, chromeBin, mts.URL, view, width, theme, len(small))
			}
		}
	}

	if dir := os.Getenv("TAKT_DASHBOARD_SHOTS"); dir != "" {
		for _, view := range []string{"full", "compact"} {
			for _, shot := range []struct {
				name, theme, menu string
				w, h              int
			}{{"desktop-light", "light", "", 1280, 1700}, {"desktop-dark", "dark", "", 1280, 1700}, {"phone-light", "light", "", 390, 3200}, {"phone-dark", "dark", "", 390, 3200},
				// The ⋯ menu open: a Linux KVM host, a Mac, and a machine not used.
				{"menu-linux-desktop-light", "light", "gpu-box", 1280, 1700}, {"menu-linux-phone-dark", "dark", "gpu-box", 390, 3200},
				{"menu-mac-phone-light", "light", "mac-studio", 390, 3200}, {"menu-mac-desktop-dark", "dark", "mac-studio", 1280, 1700},
				{"menu-notused-phone-light", "light", "thinkpad", 360, 3200},
				// A machine nothing can sleep and wake: its menu says why.
				{"menu-nosleep-desktop-light", "light", "macbook-pro", 1280, 1700}, {"menu-nosleep-phone-dark", "dark", "macbook-pro", 390, 3200}} {
				path := filepath.Join(dir, "dashboard-"+view+"-"+shot.name+".png")
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				err := exec.CommandContext(ctx, chromeBin, "--headless=new", "--disable-gpu", "--hide-scrollbars",
					fmt.Sprintf("--window-size=%d,%d", shot.w, shot.h), "--virtual-time-budget=1500",
					"--screenshot="+path, fmt.Sprintf("%s/?theme=%s&view=%s&nosse=1&power=thinkpad&log=open&menu=%s", mts.URL, shot.theme, view, shot.menu)).Run()
				cancel()
				if err != nil {
					t.Fatalf("screenshot %s %s: %v", view, shot.name, err)
				}
				t.Logf("screenshot %s", path)
			}
		}
	}
}

// layoutResult is what the /measure page writes once it has checked a view.
type layoutResult struct {
	InnerWidth   int      `json:"innerWidth"`
	ScrollWidth  int      `json:"scrollWidth"`
	Clipped      []string `json:"clipped"`
	Outside      []string `json:"outside"`
	ViewBtn      string   `json:"viewBtn"`
	CompactShown bool     `json:"compactShown"`
	LanesShown   bool     `json:"lanesShown"`
	QueueShown   bool     `json:"queueShown"`
	Ctls         struct {
		GPU, Laptop, Local, Studio, Nuc, Thinkpad, Builder, VPS, MBP string
	} `json:"ctls"`
	TogglesOK bool   `json:"togglesOK"`
	CantOK    bool   `json:"cantOK"`
	QuietOK   bool   `json:"quietOK"`
	PausedOK  bool   `json:"pausedOK"`
	KeepOK    bool   `json:"keepOK"`
	PowerOK   bool   `json:"powerOK"`
	VMOK      bool   `json:"vmOK"`
	VMDiskOK  bool   `json:"vmDiskOK"`
	Stats     string `json:"stats"`
	Card      struct {
		GPUBtn, LaptopBtn, GPULbls, GPUCap string
		LaptopStats, LaptopDrawer          bool
		StatsFirst                         bool
		DozingLine                         string
		Stacked                            int
	} `json:"card"`
	Needs struct {
		Shown, UnderHeader, Fix bool
		OneALine                bool `json:"oneALine"`
		ActsAligned             bool `json:"actsAligned"`
		Items                   []string
		Approve                 string
	} `json:"needs"`
	StatesOK     bool     `json:"statesOK"`
	LongHeads    []string `json:"longHeads"`
	GPURows      int      `json:"gpuRows"`
	Session      string   `json:"session"`
	Stall        string   `json:"stall"`
	GPUSegs      int      `json:"gpuSegs"`
	LocalRows    int      `json:"localRows"`
	RunningLists int      `json:"runningLists"`
	Run1         *struct {
		Who, Pills, Meta string
	} `json:"run1"`
	GPUBPills string `json:"gpuBPills"`
	Menu      struct {
		Open, NotUsed, Toggled, Escape, Outside bool
		GPU, Mac, Thinkpad                      string
	} `json:"menu"`
	OffRow  []string `json:"offRow"`
	StaleOK bool     `json:"staleOK"`
	HoverOK bool     `json:"hoverOK"`
	Queue   struct {
		Rooms         int      `json:"rooms"`
		RoomText      string   `json:"roomText"`
		Images        []string `json:"images"`
		SharedOwnWhy  int      `json:"sharedOwnWhy"`
		SharedWhyText string   `json:"sharedWhyText"`
		Named         string   `json:"named"`
		Canary        string   `json:"canary"`
		Worktree      string   `json:"worktree"`
		Q1Pills       string   `json:"q1Pills"`
		Items         int      `json:"items"`
		Lines         int      `json:"lines"`
		TallLines     []string `json:"tallLines"`
		CutWhy        []string `json:"cutWhy"`
		Calm          bool     `json:"calm"`
		RoomParts     []string `json:"roomParts"`
		RoomClosed    bool     `json:"roomClosed"`
	} `json:"queue"`
	Log struct {
		JobPills string `json:"jobPills"`
		Event    string `json:"event"`
		Order    string `json:"order"`
	} `json:"log"`
	Details struct {
		Run, Queue, Log, Closed bool
	} `json:"details"`
	NoSleep struct {
		MBP, VPS, Local, GPU string
	} `json:"noSleep"`
	CheckOK   bool `json:"checkOK"`
	CopyOK    bool `json:"copyOK"`
	DismissOK bool `json:"dismissOK"`
	RetryOK   bool `json:"retryOK"`
}

// measure loads the dashboard in one view at one width and theme inside the
// /measure page and checks what that view must show.
func measure(t *testing.T, chromeBin, base, view string, width int, theme string, small int) {
	t.Helper()
	url := fmt.Sprintf("%s/measure?w=%d&theme=%s&view=%s", base, width, theme, view)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	out, err := exec.CommandContext(ctx, chromeBin,
		"--headless=new", "--disable-gpu",
		"--window-size=1440,1000",
		"--virtual-time-budget=1200",
		"--dump-dom", url,
	).Output()
	cancel()
	if err != nil {
		t.Fatalf("chromium %s %dpx %s failed: %v", view, width, theme, err)
	}
	dom := string(out)
	start := strings.Index(dom, `<pre id="overflow-result">`)
	if start < 0 {
		t.Fatalf("missing overflow-result in %s view at %dpx %s", view, width, theme)
	}
	rest := dom[start+len(`<pre id="overflow-result">`):]
	end := strings.Index(rest, `</pre>`)
	if end < 0 {
		t.Fatalf("unterminated overflow-result in %s view at %dpx %s", view, width, theme)
	}
	var m layoutResult
	if err := json.Unmarshal([]byte(strings.ReplaceAll(strings.ReplaceAll(rest[:end], "&amp;", "&"), "&lt;", "<")), &m); err != nil {
		t.Fatalf("parse overflow-result %q: %v", rest[:end], err)
	}
	at := fmt.Sprintf("%s view at %dpx (%s)", view, width, theme)
	failed := t.Failed()
	check := func(ok bool, format string, args ...any) {
		t.Helper()
		if !ok {
			t.Errorf("%s: "+format, append([]any{at}, args...)...)
		}
	}
	if m.InnerWidth != width {
		t.Fatalf("expected iframe innerWidth=%d, got %d", width, m.InnerWidth)
	}
	check(m.ScrollWidth <= m.InnerWidth, "horizontal overflow: scrollWidth=%d > innerWidth=%d", m.ScrollWidth, m.InnerWidth)
	check(len(m.Outside) == 0, "reaches past the right edge: %q", m.Outside)
	check(len(m.Clipped) == 0, "job text clipped: %q", m.Clipped)
	check(m.QueueShown, "queue with queued jobs is hidden")
	if view == "full" {
		check(m.ViewBtn == "Compact" && m.LanesShown && !m.CompactShown, "button %q, lanes shown %v, compact shown %v", m.ViewBtn, m.LanesShown, m.CompactShown)
	} else {
		check(m.ViewBtn == "Full" && !m.LanesShown && m.CompactShown, "button %q, lanes shown %v, compact shown %v", m.ViewBtn, m.LanesShown, m.CompactShown)
	}

	// The controls, in order. Sleep is disabled while gpu-box runs jobs, but there.
	c := m.Ctls
	check(c.GPU == "Auto-sleep,Interactive,⋯", "gpu-box controls %q", c.GPU)
	check(c.Laptop == "Auto-sleep,Interactive,⋯", "laptop controls %q", c.Laptop)
	check(c.Local == "Interactive,⋯", "the coordinator's controls %q", c.Local)
	check(c.Studio == "Auto-sleep,Interactive,⋯", "mac-studio controls %q", c.Studio)
	check(c.VPS == "Interactive,⋯", "a cloud VM's controls %q, want no Auto-sleep", c.VPS)
	check(c.MBP == "Interactive,⋯", "a Mac with no built-in Ethernet: controls %q, want no Auto-sleep", c.MBP)
	ns := m.NoSleep
	check(ns.MBP == "Can't sleep and wake: no built-in Ethernet", "macbook-pro's menu says %q", ns.MBP)
	check(ns.VPS == "Can't sleep and wake: it's a virtual machine", "vps's menu says %q", ns.VPS)
	check(ns.Local == "Never sleeps: it runs the coordinator", "the coordinator's menu says %q", ns.Local)
	check(ns.GPU == "", "gpu-box's menu says %q, want nothing about sleep", ns.GPU)
	check(c.Nuc == "Wake,Auto-sleep,Interactive,⋯", "asleep nuc controls %q", c.Nuc)
	check(c.Thinkpad == "Auto-sleep,Interactive,⋯", "stopped thinkpad controls %q", c.Thinkpad)
	check(c.Builder == "", "offline mac-builder has controls %q, want none", c.Builder)
	// The ⋯ menu: what the machine runs, with what it can't have greyed.
	mm := m.Menu
	check(mm.Open, "gpu-box's menu isn't open under its head with its button expanded")
	check(mm.GPU == "Run jobs here(on),Containers,Windows VMs(on)", "gpu-box's menu %q", mm.GPU)
	check(mm.Mac == "Run jobs here(on),Containers,macOS VMs(on),Linux VM for containers(on)", "mac-studio's menu %q", mm.Mac)
	check(mm.Thinkpad == "Run jobs here(off)", "thinkpad's menu starts %q, want Run jobs here off", mm.Thinkpad)
	check(mm.NotUsed, "thinkpad's row doesn't say \"jobs off\", or gpu-box's does")
	check(mm.Toggled, "turning Windows VMs off from the menu didn't ask the coordinator and say the image is deleted")
	check(mm.Escape, "Escape didn't close the menu and focus its button")
	check(mm.Outside, "a click outside didn't close the menu")
	if view == "compact" && width >= 1024 {
		check(len(m.OffRow) == 0, "machines whose bars or count leave the name's row, or whose state and controls overlap: %q", m.OffRow)
	}
	check(m.TogglesOK, "Auto isn't pressed and filled on gpu-box and an outline on the laptop, or Interactive isn't on for the laptop and off for gpu-box")
	check(m.CantOK, "mac-studio's dashed Auto-sleep isn't shown closed")
	check(m.QuietOK, "thinkpad, auto-sleep off, has no dashed Auto-sleep that says why")
	check(m.PausedOK, "stopped thinkpad has no paused dot, says \"stopped since\", or shows jobs")
	check(m.KeepOK, "the laptop's strips don't hatch what Interactive mode keeps, or gpu-box's do")
	check(m.PowerOK, "thinkpad's Can't auto-sleep card isn't under its head with both problems, their fixes, Copy and Check again")
	check(m.VMDiskOK, "mac-studio's row doesn't say \"Linux VM 2%% free\", or gpu-box's says something")
	check(m.VMOK, "vps has an Auto-sleep, a power card or Interactive setup")
	check(m.StatesOK, "getting ready, needs setup, asleep, offline since or off since isn't shown")
	check(m.HoverOK, "hovering a segment didn't highlight just its row")
	// Needs you: the machines asking to join first, then what only a
	// person can fix, in the machines' order, each leading to its fix.
	// More than four items: those of one kind say it once.
	ny := m.Needs
	check(ny.Shown && ny.UnderHeader, "the needs-you list isn't shown under the header")
	check(ny.OneALine, "needs-you items share a line")
	check(ny.ActsAligned, "needs-you actions aren't lined up in one column")
	wantNY := []string{
		"studio-2 (192.168.1.40) asks to join with code K7P-4QX Approve Deny",
		"cloud-box asks to join with code 9TQ-2MD Approve Deny",
		"Docker isn't usable on laptop and render-node-basement-gpu Show fix",
		"Linux VM on mac-studio is nearly out of disk Show",
		"zenbook-windows is asleep and won't wake: open its lid or press its power button Show",
	}
	check(strings.Join(ny.Items, "\n") == strings.Join(wantNY, "\n"), "needs-you items:\n%s\nwant:\n%s", strings.Join(ny.Items, "\n"), strings.Join(wantNY, "\n"))
	check(ny.Approve == "K7P-4QX,9TQ-2MD", "Approve buttons for %q", ny.Approve)
	check(ny.Fix, "following laptop's item didn't show laptop with its Docker fix")
	// The machines with the longest header tags are there, saying them.
	if len(m.LongHeads) != 3 {
		t.Fatalf("%s: long header machines %q", at, m.LongHeads)
	}
	zen, old, render := m.LongHeads[0], m.LongHeads[1], m.LongHeads[2]
	if view == "full" {
		check(strings.Contains(zen, "asleep since yesterday 23:14 · won't wake"), "zenbook-windows's head %q", zen)
		check(strings.Contains(old, "offline since 30 Nov 23:50") && strings.Contains(old, "jobs off"), "workstation-old's head %q", old)
	} else {
		check(strings.Contains(zen, "zenbook-windows asleep"), "zenbook-windows's line %q", zen)
		check(strings.Contains(old, "offline since 30 Nov 23:50"), "workstation-old's line %q", old)
	}
	check(strings.Contains(render, "render-node-basement-gpu") && strings.Contains(render, "needs setup"), "render-node-basement-gpu's head %q", render)

	if view == "full" {
		s := m.Stats
		check(strings.Contains(s, "load 5.4") && strings.Contains(s, "pressure 0.1%") && strings.Contains(s, "· 23.4G free"),
			"gpu-box's stats strip %q doesn't say load, pressure and free memory", s)
		for _, gone := range []string{"session", "cap", "jobs", "stalled"} {
			check(!strings.Contains(s, gone), "gpu-box's stats strip %q says %q: a session or job belongs in its own row", s, gone)
		}
		for _, gone := range []string{" ld ", "PSI", " res", "/12c", "▴", "▾"} {
			check(!strings.Contains(s, gone), "gpu-box's stats strip %q still says %q", s, gone)
		}
		// Every online machine shows its live figures, always (never behind
		// a button); only their history waits for its History button.
		cd := m.Card
		check(cd.LaptopStats, "laptop's stats strip is hidden: a machine's stats always show")
		check(cd.StatsFirst, "laptop's stats strip isn't above its reservation bars")
		check(cd.DozingLine == "Going to sleep: Takt wakes it when a job needs it", "a machine going to sleep says %q", cd.DozingLine)
		check(cd.GPUBtn == "Hide history" && cd.LaptopBtn == "History" && !cd.LaptopDrawer, "History buttons %q and %q, laptop history shown %v: want gpu-box open, laptop closed", cd.GPUBtn, cd.LaptopBtn, cd.LaptopDrawer)
		check(cd.GPULbls == "CPU,Memory" && cd.Stacked > 0, "gpu-box bar labels %q, %d stats labels written downwards: want the strip's labels vertical", cd.GPULbls, cd.Stacked)
		check(strings.Contains(cd.GPUCap, "10 of 12 cores reserved · 90% busy") && strings.Contains(cd.GPUCap, "of 32G reserved · 23.4G free"), "gpu-box bars say %q", cd.GPUCap)
		check(m.StaleOK, "offline mac-builder still shows its last-known figures")
	} else {
		check(m.RunningLists == 0, "compact view still has a separate Running list")
	}
	// A session stalled at its cap: a row of its own under its machine,
	// with its biggest processes once clicked; a job waiting for memory
	// says so in its row.
	check(strings.Contains(m.Session, "Claude session webapp | at its 12G cap · 98% stalled") && strings.Contains(m.Session, "12.5G") &&
		strings.Contains(m.Session, "pid 600 ruby bin/minitest-queue · 3.1G") && strings.Contains(m.Session, "takt-agent-claude-4242.scope"),
		"gpu-box's session row %q", m.Session)
	check(strings.Contains(m.Stall, "waiting for memory 33%"), "gpu-a's row %q doesn't say it waits for memory", m.Stall)
	// Jobs: under their machine in both views, drawn alike.
	check(m.GPURows == small && m.GPUSegs == 2*small, "gpu-box: %d rows and %d segments, want %d and %d", m.GPURows, m.GPUSegs, small, 2*small)
	check(m.LocalRows == 1, "the coordinator's machine has %d job rows, want 1", m.LocalRows)
	if m.Run1 == nil {
		t.Errorf("%s: the running job on the coordinator's machine is missing", at)
	} else {
		check(m.Run1.Who == "Claude · webapp", "running job's who %q, want the harness's short name and project, no pane", m.Run1.Who)
		check(m.Run1.Pills == "here,browser", "running job's pills %q", m.Run1.Pills)
		check(strings.HasPrefix(m.Run1.Meta, "4 cores 8G "), "running job's meta %q", m.Run1.Meta)
	}
	check(m.GPUBPills == "", "a job on gpu-box repeats what its lane says: %q", m.GPUBPills)

	q := m.Queue
	check(q.Rooms == 1 && q.RoomText == "3 jobs wait for room Show machines", "%d shared lines, %q, want one counting the 3 jobs", q.Rooms, q.RoomText)
	check(len(q.RoomParts) == 3 && strings.HasPrefix(q.RoomParts[0], "tower: 0 of 4 cores free") && strings.HasPrefix(q.RoomParts[1], "gpu-box: 2 of 12 cores free") && strings.HasPrefix(q.RoomParts[2], "dozing: asleep since") && q.RoomClosed,
		"a click on the room line shows %q, want tower's and gpu-box's room, dozing asleep, and a second click hides it", q.RoomParts)
	// Each job says why it waits in a sentence about the job, never in red.
	check(q.SharedOwnWhy == 3 && q.SharedWhyText == "Waits for 8 free cores", "a job waiting for the shared room says %q", q.SharedWhyText)
	check(strings.Count(q.Canary, "gpu-box") == 1 && strings.Contains(q.Canary, "Waits for 6 free cores on gpu-box") && !strings.Contains(q.Canary, "cores free ("),
		"canary's row %q, want \"Waits for 6 free cores on gpu-box\"", q.Canary)
	check(q.Calm, "a queue reason or the room line is in a warning colour")
	check(len(q.CutWhy) == 0, "queue reasons cut short: %q", q.CutWhy)
	// Jobs tied to one machine for lack of an image say so on the job, not
	// in a note apart from it.
	check(len(q.Images) == 3 && q.Images[0] == "Runs only on tower: shop has no image. Add a .devcontainer to run it on every machine." && q.Images[1] == "Runs only on tower: blog has no image. Add a .devcontainer to run it on every machine.",
		"the no-image lines %q", q.Images)
	// The compact queue line leaves who asked to the details.
	check((view == "compact" || strings.Contains(q.Worktree, "Claude · takt")) && !strings.Contains(q.Worktree, "agent-ad88") && !strings.Contains(q.Worktree, "pBZ"),
		"worktree job %q, want Claude and the project takt, not the worktree or the pane", q.Worktree)
	check(q.Q1Pills == "vaapi", "queued job's pills %q", q.Q1Pills)
	check(strings.Contains(q.Named, "llmlib: full suite (all providers)"), "a job named with parentheses shows %q, want its name", q.Named)
	if view == "compact" {
		check(q.Lines == 9 && q.Items == 9 && len(q.TallLines) == 0, "compact queue: %d lines of %d jobs, taller than one line: %q", q.Lines, q.Items, q.TallLines)
	} else {
		check(q.Lines == 0 && q.Items == 9, "full queue: %d rows, %d compact lines", q.Items, q.Lines)
	}
	check(m.Log.JobPills == "cuda", "the failed job's pills in the log %q", m.Log.JobPills)
	check(strings.Contains(m.Log.Event, "Windows image download failed") && strings.Contains(m.Log.Event, "gpu-box"), "machine event %q", m.Log.Event)
	check(m.Log.Order == "ev1,20261129-033000-done1", "log order %q, want the newest first", m.Log.Order)

	d := m.Details
	check(d.Run && d.Closed, "clicking a running job didn't open its details (command, session, features, use, machine) and close them again")
	check(d.Queue, "Enter on a queued job didn't open its details with the full wait reason, session and command")
	check(d.Log, "clicking a log row didn't open its details with the exit and peak memory")
	check(m.CheckOK, "opening mac-studio's card and checking again after the fix didn't close it and show Auto")
	check(m.CopyOK, "Copy didn't put thinkpad's suspend fix on the clipboard and say Copied")
	check(m.RetryOK, "Retry now didn't ask to retry the machine event and show it working")
	check(m.DismissOK, "the X didn't dismiss the machine event")
	if !failed && !t.Failed() {
		t.Logf("%s: OK (scrollWidth=%d <= innerWidth=%d)", at, m.ScrollWidth, m.InnerWidth)
	}
}
