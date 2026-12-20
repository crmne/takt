package panel

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/BurntSushi/toml"

	"takt.now/takt/extensions/herdr/desktop"
	"takt.now/takt/internal/accounts"
	"takt.now/takt/internal/model"
)

func sampleAccounts() accounts.Snapshot {
	return accounts.Snapshot{Providers: []accounts.Provider{{
		ID: "claude", Name: "Claude Code", Active: "Primary", Switchable: true, AutoSupported: true,
		Impact: "Future sessions only.",
		Accounts: []accounts.Account{
			{ID: "Primary", Name: "Home", Usage: accounts.Usage{Plan: "Pro", Windows: []accounts.Window{{Name: "Session", Used: 27.5, Reset: "2026-03-01T04:30:00Z"}}}},
			{ID: "Work", Name: "Office", Usage: accounts.Usage{Windows: []accounts.Window{{Name: "Weekly", Used: 0}}}},
		},
	}}}
}

func TestAccounts(t *testing.T) {
	now := time.Date(2026, 3, 1, 1, 30, 0, 0, time.UTC)
	a := sampleAccounts()
	s := accountRows(a, now, false)
	if len(s.Rows) != 2 || s.Summary != "2 accounts · 1 provider" {
		t.Fatal(s)
	}
	active, other := s.Rows[0], s.Rows[1]
	if active.Auto == nil || *active.Auto || active.Switch || !active.Highlight || !other.Switch || other.Auto != nil {
		t.Fatal(s)
	}
	if m := active.Meters[0]; m.Used != 27.5 || m.Hint != "3h 00m" {
		t.Fatal(m)
	}
	if len(other.Meters) != 1 || other.Meters[0].Used != 0 {
		t.Fatal(other)
	}
	a.Providers[0].AutoSupported = false
	a.Providers[0].Accounts[0].Stale = true
	a.Providers[0].Accounts[0].Warning = "Last known limits"
	r := accountRows(a, now, false).Rows[0]
	if r.Auto != nil || r.Warning != "Last known limits" {
		t.Fatal(r)
	}
	a.Providers[0].Switchable = false
	if accountRows(a, now, false).Rows[1].Switch {
		t.Fatal("read-only account offered a switch")
	}
	if accountRows(accounts.Snapshot{}, now, false).Empty == "" {
		t.Fatal("missing empty state")
	}
}

func TestConfirmation(t *testing.T) {
	s := screen{snapshot: accountRows(sampleAccounts(), time.Now(), false)}
	if ok, args := s.key('a'); ok || args != nil || s.pending == nil {
		t.Fatal("auto changed before confirmation")
	}
	if !strings.Contains(s.pending.text, "Future sessions only.") {
		t.Fatal("missing impact")
	}
	if s.canConfirm(26, 7) || !s.canConfirm(80, 24) {
		t.Fatal("unsafe confirmation size")
	}
	if ok, args := s.key('n'); ok || args != nil || s.pending != nil {
		t.Fatal("cancel failed")
	}
	s.key('a')
	if ok, args := s.key('y'); !ok || !slices.Equal(args, []string{"auto", "claude", "on"}) {
		t.Fatal(args)
	}
	s.key('j')
	if ok, args := s.key('\r'); ok || args != nil || s.pending == nil {
		t.Fatal("switch changed without confirmation")
	}
	if ok, args := s.key('y'); !ok || !slices.Equal(args, []string{"use", "claude", "Work"}) {
		t.Fatal(args)
	}
	if ok, args := s.key('2'); !ok || args != nil || s.View != "fleet" || len(s.Rows) != 0 {
		t.Fatal(s)
	}
}

func TestDemoAndNarrowTerminal(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, view := range views {
		data, err := read(t.Context(), t.TempDir(), view, true)
		if err != nil || !data.Demo || len(data.Rows) == 0 || data.View != view {
			t.Fatalf("%s: %v %+v", view, err, data)
		}
		for _, r := range data.Rows {
			if r.Switch || r.Auto != nil {
				t.Fatalf("demo profile offers a change: %+v", r)
			}
		}
		s := screen{snapshot: data}
		for _, w := range []int{28, 30, 34, 49, 80, 120} {
			for i := range s.Rows {
				s.index = i
				text := s.render(w, 18, true)
				lines := strings.Split(text, "\n")
				if len(lines) != 18 {
					t.Fatal(text)
				}
				for _, line := range lines {
					if width(line) > w {
						t.Errorf("%s width %d: %q", view, w, line)
					}
				}
			}
		}
		if strings.Contains(s.render(80, 0, false), "\x1b") {
			t.Fatal("piped output included escapes")
		}
	}
}

func TestProjection(t *testing.T) {
	private := "private-field"
	j := model.Job{ID: "job", State: model.StateRunning, Machine: "worker", Kind: "Build\x1b[2J\nname", Command: private, Env: []string{private}, SecretNames: []string{private}}
	s := fleet(model.StatusSummary{Running: []model.Job{j}}, time.Now())
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), private) || strings.ContainsAny(s.Rows[0].Title, "\x1b\n") {
		t.Fatal(string(b), err)
	}
	if fleet(model.StatusSummary{}, time.Now()).Empty == "" {
		t.Fatal("missing fleet empty state")
	}

}

func TestHerdrEntryPoints(t *testing.T) {
	var plugin struct {
		ID    string
		Panes []struct {
			ID      string
			Command []string
		}
	}
	var mod struct {
		Palette []struct {
			Command string
			Args    struct {
				Mod   string
				Props struct{ View string }
			}
		}
	}
	manifest, err := files.ReadFile("tui/herdr-plugin.toml")
	if err != nil {
		t.Fatal(err)
	}
	if err := toml.Unmarshal(manifest, &plugin); err != nil {
		t.Fatal(err)
	}
	data, err := desktop.Files.ReadFile("mods/takt/mod.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &mod); err != nil {
		t.Fatal(err)
	}
	if plugin.ID != "takt" || len(plugin.Panes) != len(views) || len(mod.Palette) != len(views)+1 || mod.Palette[len(views)].Command != "mod.open" {
		t.Fatal(plugin, mod)
	}
	for i, view := range views {
		p, c := plugin.Panes[i], mod.Palette[i]
		if p.ID != view || !slices.Equal(p.Command, []string{"takt", "panel", view}) || c.Command != "pane.split" || c.Args.Mod != "takt" || c.Args.Props.View != view {
			t.Fatal(p, c)
		}
	}
}

func TestInstallPreservesPersonalFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_APP_HOME", dir)
	path := filepath.Join(dir, "mods", "takt")
	if err := Configure("desktop", true); err != nil {
		t.Fatal(err)
	}
	if err := Configure("desktop", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "gpui-kit.d.ts")); !os.IsNotExist(err) {
		t.Fatal("editor files installed")
	}
	file := filepath.Join(path, "main.js")
	if err := os.WriteFile(file, []byte("personal"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, install := range []bool{false, true} {
		if err := Configure("desktop", install); err == nil {
			t.Fatal("touched edits")
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != "personal" {
			t.Fatal(err)
		}
	}
	t.Setenv("HERDR_APP_HOME", t.TempDir())
	if err := Configure("desktop", true); err != nil {
		t.Fatal(err)
	}
	if err := Configure("desktop", false); err != nil {
		t.Fatal(err)
	}
	if err := Configure("desktop", false); err != nil {
		t.Fatal(err)
	}
}

func TestBundleUpgrade(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plugin")
	old := fstest.MapFS{"main.js": &fstest.MapFile{Data: []byte("old")}}
	updated := fstest.MapFS{"main.js": &fstest.MapFile{Data: []byte("updated")}}
	for _, src := range []fs.FS{old, updated} {
		if err := desktop.SyncBundle(dir, src, true, nil); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "main.js"))
	if err != nil || string(b) != "updated" {
		t.Fatal(err, string(b))
	}
	if err := os.WriteFile(filepath.Join(dir, "notes"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := desktop.SyncBundle(dir, updated, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := desktop.SyncBundle(dir, updated, true, nil); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "notes")); err != nil || string(b) != "mine" {
		t.Fatal(err)
	}
}

func TestModelMarkers(t *testing.T) {
	a := sampleAccounts()
	p := &a.Providers[0].Accounts[0]
	now := time.Now()
	p.Updated = now.Add(-14 * time.Minute).Format(time.RFC3339)
	p.Stale = true
	p.Warning = accounts.SavedLimits
	p.Windows = []accounts.Window{{Name: "Fable Weekly", Used: 72}, {Name: "Weekly (7-day)", Used: 35}, {Name: "Other Session", Used: 28}}
	r := accountRows(a, now, false).Rows[0]
	if len(r.Meters) != 2 || r.Meters[0].Name != "Weekly" || r.Meters[0].Used != 35 || len(r.Meters[0].Markers) != 1 || r.Meters[0].Markers[0] != (marker{"Fable", 72}) || !strings.Contains(r.Meters[0].Tooltip, "Fable 72") || r.Meters[1].Name != "Other Session" || r.Detail != "Updated 14m ago" || r.Warning != "" {
		t.Fatal(r)
	}
}

func TestFleetUsesJobMeasurements(t *testing.T) {
	st := model.StatusSummary{Machines: []model.MachineStatus{{Machine: model.Machine{Name: "atlas", JobsCPUCores: map[string]float64{"one": 0}, JobsMemMB: map[string]int{"one": 314}}}}, Running: []model.Job{{ID: "one", Machine: "atlas", Priority: model.PriorityShip, ReservedCores: 8, ReservedMemMB: 2048, State: model.StateRunning}, {ID: "two", Machine: "atlas", ReservedCores: 3, ReservedMemMB: 1024, State: model.StateRunning}}, Queued: []model.Job{{ID: "three", State: model.StateQueued, WaitReason: "needs GPU"}}}
	v := fleet(st, time.Now())
	if len(v.Rows) != 4 || v.Rows[1].CPU != 0 || v.Rows[1].Memory != 314 || v.Rows[1].Priority != "P0" || v.Rows[2].CPU != 3 || v.Rows[2].Memory != 1024 || v.Rows[3].Warning != "needs GPU" {
		t.Fatal(v)
	}
}

// A job whose files are still arriving is in the queue, waiting for its own
// upload, with no ID for a panel to open or cancel.
func TestAnUploadIsAQueueRow(t *testing.T) {
	now := time.Now()
	st := model.StatusSummary{Machines: []model.MachineStatus{{Machine: model.Machine{Name: "atlas"}}},
		Queued:  []model.Job{{ID: "three", State: model.StateQueued, WaitReason: "needs GPU"}},
		Uploads: []model.Upload{{Name: "app: unit tests", Project: "app", Priority: model.PriorityShip, RequestedBy: "Claude Code (w1:abc)", Submitter: "notebook", StartedAt: now.Add(-12 * time.Second), Bytes: 312 << 20, TotalBytes: 740 << 20}}}
	v := fleet(st, now)
	r := v.Rows[len(v.Rows)-1]
	if len(v.Rows) != 3 || r.Kind != "queue" || r.ID != "" || r.Job != nil || r.Title != "app: unit tests" || r.Priority != "P0" ||
		r.WaitShort != "upload 42%" || r.Hint != "wait 12s" || r.Who != "Claude · app" || !strings.Contains(r.Warning, "from notebook to the coordinator (312 MB of about 740 MB)") ||
		!strings.Contains(v.Summary, "2 queued") {
		t.Fatalf("%+v\n%s", r, v.Summary)
	}
}

func TestStripUsesLatestSamplesAndOnlyMeasuredRates(t *testing.T) {
	m := model.Machine{OS: "windows", Online: true, History: make([]model.TelemetryPoint, 24),
		Telemetry: &model.MachineTelemetry{NetKnown: true, NetRxBPS: 2048}}
	m.History[4] = model.TelemetryPoint{CPUUser: 17, CPUSys: 3}
	m.History[23] = model.TelemetryPoint{NetRxBPS: 2048, NetTxBPS: 7}
	stats := hostStats(m)
	if len(stats) != 2 || stats[0].Hint != "" || len(stats[0].Samples) != 20 || stats[0].Samples[0] != [2]int{17, 3} ||
		stats[1].Name != "NET" || stats[1].Samples[19] != [2]int{2048, 7} {
		t.Fatal(stats)
	}
	m.Online = false
	if got := fleet(model.StatusSummary{Machines: []model.MachineStatus{{Machine: m}}}, time.Now()); len(got.Rows[0].Stats) != 0 {
		t.Fatal(got)
	}
}

func TestHideAccountsWithoutUsage(t *testing.T) {
	a := sampleAccounts()
	a.Providers[0].Accounts[0].Windows = nil
	a.Providers = append(a.Providers, accounts.Provider{ID: "codex", Accounts: []accounts.Account{{ID: "missing"}}})
	s := accountRows(a, time.Now(), false)
	if len(s.Rows) != 1 || s.Rows[0].Account != "Work" || !s.Rows[0].Switch || s.Rows[0].Auto == nil || s.Summary != "1 account · 1 provider" {
		t.Fatal(s)
	}
	a.Providers[0].Accounts[1].Windows = nil
	if s := accountRows(a, time.Now(), false); len(s.Rows) != 0 || s.Empty == "" {
		t.Fatal(s)
	}
}

// The first steps end with an agent's job, with one machine or many.
func TestFirstStepsEndWithAnAgentsJob(t *testing.T) {
	for by, want := range map[string]bool{"ann": false, "Claude Code (w1:p1)": true, "Codex": true} {
		s := fleet(model.StatusSummary{Recent: []model.Job{{ID: "one", RequestedBy: by}}}, time.Now())
		if s.Started != want {
			t.Errorf("%q: started %v", by, s.Started)
		}
	}
}

func TestDashboardDetails(t *testing.T) {
	now := time.Now()
	j := model.Job{ID: "one", ExitCode: 1, State: model.StateFailed, Kind: "Test", Project: "app", StartedAt: now.Add(-121 * time.Second), EndedAt: now, Command: "private-field", Env: []string{"private-field"}, SecretNames: []string{"private-field"}}
	s := fleet(model.StatusSummary{Recent: []model.Job{j}, Pairs: []model.PairPending{{Code: "private-field"}}, P90SubmitSec: 123, OtherFleets: []model.OtherFleet{{Name: "chalk", MergeCommand: "takt fleet merge nuc", Here: "nuc"}}}, now)
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), "private-field") || s.PendingPairs != 1 || len(s.OtherFleets) != 1 || !strings.Contains(s.OtherFleets[0], "run on chalk: takt fleet merge nuc. With chalk as coordinator, run on nuc: takt fleet merge chalk") || len(s.Log) != 1 || s.Log[0].Hint != "2m01s" || s.Log[0].Badge != "failed" || s.Log[0].ExitCode != 1 || s.Wait != "wait p50 0s · p90 2m03s" {
		t.Fatal(s, err)
	}
	m := model.MachineStatus{Machine: model.Machine{AsleepSince: now}}
	if got := fleet(model.StatusSummary{Machines: []model.MachineStatus{m}}, now); got.Rows[0].At != now.UnixMilli() {
		t.Fatal("missing sleep time")
	}
	if !machinePanelFor(m).CanWake {
		t.Fatal("missing wake action")
	}
	m.LidClosed = true
	if machinePanelFor(m).CanWake {
		t.Fatal("offered wake with lid closed")
	}
	if got := fleet(model.StatusSummary{Machines: []model.MachineStatus{m}}, now); got.Rows[0].Badge != "Asleep (lid closed)" {
		t.Fatal(got.Rows[0].Badge)
	}
	m.LidClosed, m.WakeFailures = false, 3
	if got := fleet(model.StatusSummary{Machines: []model.MachineStatus{m}}, now); got.Rows[0].Badge != "Asleep · won't wake" || got.Rows[0].Host.CanWake {
		t.Fatal(got.Rows[0])
	}
}

func TestDashboardReservationsAndMetrics(t *testing.T) {
	m := model.MachineStatus{InteractiveOn: true, InteractiveCores: 2, InteractiveMemMB: 512, Machine: model.Machine{
		OS: "linux", Online: true,
		MemTotalMB: 8192, MemAvailMB: 2048, MemMeasured: true, JobsBudgetMB: 6144,
		Telemetry: &model.MachineTelemetry{SwapTotalMB: 2048, SwapUsedMB: 256},
	}}
	h := machinePanelFor(m)
	if h.Free != 2048 || h.ReservedCPU != 2 || h.ReservedMem != 512 || h.Budget != 6144 {
		t.Fatal(h)
	}
	if memory := hostStats(m.Machine)[1]; memory.Value != "75% · 2G free" || memory.Hint != "pressure 0.0%" {
		t.Fatal(memory)
	}
	rings := h.Metrics[1].Rings
	if len(rings) != 3 || rings[0].Used != 75 || rings[1].Used != 12.5 || rings[2].Name != "PSI" {
		t.Fatal(rings)
	}
	m.InteractiveOn, m.MemMeasured = false, false
	if h := machinePanelFor(m); h.ReservedCPU != 0 || h.ReservedMem != 0 || h.Budget != 0 {
		t.Fatal(h)
	}
	j := model.Job{State: model.StateRunning, VM: "windows", Step: "image", Needs: model.Needs{Features: []string{"windows", "on:atlas", "gpu"}}}
	if tags := jobRow(j, &m, time.Now()).Tags; strings.Join(tags, ",") != "building image,windows,gpu" {
		t.Fatal(tags)
	}
}

func TestFleetVRAMAndQueueReason(t *testing.T) {
	m := model.MachineStatus{Machine: model.Machine{Online: true, GPUs: []model.GPU{{Model: "card", MemMB: 8192, MemUsedMB: 1024}}}}
	if v := machinePanelFor(m).VRAM; len(v) != 1 || v[0].UsedMB != 1024 || v[0].HeldMB != 0 {
		t.Fatal("older coordinator physical reading", v)
	}
	m.VRAM = []model.VRAMBar{{TotalMB: 8192, UsedMB: 1024, HeldMB: 512}}
	if v := machinePanelFor(m).VRAM; len(v) != 1 || v[0].HeldMB != 512 {
		t.Fatal(v)
	}
	r := jobRow(model.Job{State: model.StateQueued, WaitShort: "Waits for GPU memory", WaitReason: "Needs 14G of GPU memory"}, nil, time.Now())
	if r.WaitShort != "Waits for GPU memory" || r.Warning != "Needs 14G of GPU memory" {
		t.Fatal(r)
	}
}

func TestFleetLegacyMixedCards(t *testing.T) {
	m := model.MachineStatus{Machine: model.Machine{Online: true, GPUs: []model.GPU{
		{Vendor: "nvidia", MemMB: 24576, MemUsedMB: 8192}, {Vendor: "amd", MemMB: 2048, MemUsedMB: 15},
	}}, VRAM: []model.VRAMBar{{TotalMB: 24576, UsedMB: 8192, HeldMB: 1024}, {TotalMB: 26624, UsedMB: 9000, Reserved: true}}}
	v := machinePanelFor(m).VRAM
	if len(v) != 2 || v[0].HeldMB != 1024 || v[1].Number != 2 || v[1].TotalMB != 2048 || v[1].UsedMB != 15 || !v[1].UsageOnly {
		t.Fatal(v)
	}
}

func TestJobDetailProjection(t *testing.T) {
	j := model.Job{ID: "one", RequestedBy: "Claude Code (s1)", State: model.StateRunning, ReservedCores: 3, ReservedMemMB: 1024, Command: "private-field", WorkDir: "private-field", Needs: model.Needs{Features: []string{"on:host", "linux", "cuda"}}}
	m := model.MachineStatus{Machine: model.Machine{OS: "linux", GPUMemMeasured: true, JobsGPUMemMB: map[string]int{"one": 314}, JobsCPUCores: map[string]float64{"one": 0}}}
	r := jobRow(j, &m, time.Now())
	if !r.MeasuredCPU || r.CPU != 0 || r.Job.Cores != 3 || r.Job.Memory != 1024 || r.Job.GPU != 314 || !r.Job.HasCommand || strings.Join(r.Job.Features, ",") != "linux,cuda" {
		t.Fatal(r.Job)
	}
	j.State, j.AttachedTo, j.Reason, j.WaitReason = model.StateQueued, "two", "private-field", "private-field"
	b, err := json.Marshal([]row{r, jobRow(j, nil, time.Now())})
	if err != nil || strings.Contains(string(b), "private-field") {
		t.Fatal("private job data in panel", err)
	}
}

func TestStorageCardIncludesMeasuredZero(t *testing.T) {
	m := model.MachineStatus{Machine: model.Machine{Online: true, Storage: &model.WorkerStorage{At: time.Now(), FreeBytes: 120 << 30, ProtectedBytes: 9 << 30, RegistryBytes: 34 << 30}}}
	for _, card := range machinePanelFor(m).Metrics {
		if card.Title == "Takt storage" {
			if !slices.Equal(card.Lines, []string{"Cache disk free · 120.0 GiB", "Reclaimable · 0.0 GiB", "Protected · 9.0 GiB", "Image registry · 34.0 GiB"}) {
				t.Fatal(card)
			}
			return
		}
	}
	t.Fatal("missing storage card")
}

func TestMachinePanelDrainingAndCommandWake(t *testing.T) {
	m := model.MachineStatus{Machine: model.Machine{CommandPower: true}}
	if p := machinePanelFor(m); !p.CanWake || !p.Overflow {
		t.Fatal("offline overflow worker needs no MAC to wake")
	}
	m.WakeFailures = model.MaxWakeTries
	if machinePanelFor(m).CanWake {
		t.Fatal("worker exceeded wake attempts")
	}
	m.WakeFailures = 0
	m.Online = true
	m.DrainingSince = time.Now()
	if p := machinePanelFor(m); p.CanWake || !p.Paused {
		t.Fatal("draining worker takes no new jobs")
	}
}

func TestReauthReplacesSwitchOnlyWhenAvailable(t *testing.T) {
	a := sampleAccounts()
	a.Providers[0].Accounts[1].Reauth = true
	if r := accountRows(a, time.Now(), false).Rows[1]; !r.Reauth || r.Switch {
		t.Fatal(r)
	}
	if r := accountRows(a, time.Now(), true).Rows[1]; r.Reauth || r.Switch {
		t.Fatal("demo offered sign-in")
	}
}

func TestCreditOnlyAccount(t *testing.T) {
	a := sampleAccounts()
	zero := 0.0
	a.Providers[0].Accounts[0].Usage = accounts.Usage{Credits: &zero}
	a.Providers[0].Accounts[1].Usage = accounts.Usage{}
	s := accountRows(a, time.Now(), false)
	if len(s.Rows) != 1 || s.Rows[0].Credits == nil || *s.Rows[0].Credits != 0 {
		t.Fatal(s)
	}
}

// Every signed-in agent has a row. One that reports no limits says so on a
// quiet line; one that is not signed in stays out.
func TestSignedInAgentsWithoutAMeasurementAreListed(t *testing.T) {
	a := accounts.Snapshot{Providers: []accounts.Provider{
		{ID: "grok", Name: "Grok", Active: "primary", Accounts: []accounts.Account{{ID: "primary", Name: "primary", SignedIn: true, Stale: true,
			Usage: accounts.Usage{Plan: "X Premium"}, Warning: "Open Grok and run /usage to check limits."}}},
		{ID: "amp", Name: "Amp", Active: "primary", Accounts: []accounts.Account{{ID: "primary", Name: "primary", Stale: true, Warning: "This agent does not report its limits."}}},
	}}
	s := accountRows(a, time.Now(), false)
	if len(s.Rows) != 1 || s.Summary != "1 account · 1 provider" {
		t.Fatal(s.Rows, s.Summary)
	}
	if r := s.Rows[0]; r.Title != "Grok" || r.Subtitle != "primary · X Premium" || len(r.Meters) != 0 || r.Warning != "" ||
		r.Detail != "No measurement · Open Grok and run /usage to check limits." {
		t.Fatalf("%+v", r)
	}
}

func TestFleetNeedsOnlyBlockingFixes(t *testing.T) {
	m := model.MachineStatus{Machine: model.Machine{Online: true, Readiness: []model.ReadyItem{
		{What: "update to 1.2.3", Detail: "no package", Fix: "install"},
		{What: "VM", Blocking: true, Percent: 25},
		{What: "Git", Blocking: true, Fix: "install git"},
	}}}
	p := machinePanelFor(m)
	if !slices.Equal(p.Needs, []string{"Git · install git"}) || len(p.Readiness) != 3 {
		t.Fatalf("needs %v, readiness %v", p.Needs, p.Readiness)
	}
	m.Online = false
	m.Upgrade = "Upgrading…"
	p = machinePanelFor(m)
	if p.Upgrade != m.Upgrade || len(p.Needs)+len(p.Readiness) != 0 {
		t.Fatalf("during restart: %+v", p)
	}
}

// Takt's services may run under another account than the panel's owner, so
// the panel itself brings its files to the running build.
func TestRefreshUpdatesInstalledPanels(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	t.Setenv("HERDR_APP_HOME", filepath.Join(home, "herdr-app"))
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	mod := filepath.Join(home, "herdr-app", "mods", "takt")
	tui := filepath.Join(config, "takt", "herdr-tui")
	Refresh()
	for _, p := range []string{mod, tui} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("installed %s unasked", p)
		}
	}
	old := fstest.MapFS{"main.js": {Data: []byte("old")}}
	if err := desktop.SyncBundle(mod, old, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := desktop.SyncBundle(tui, fstest.MapFS{"herdr-plugin.toml": {Data: []byte("old")}}, true, nil); err != nil {
		t.Fatal(err)
	}
	Refresh()
	for _, f := range []string{filepath.Join(mod, "main.js"), filepath.Join(tui, "herdr-plugin.toml")} {
		if b, err := os.ReadFile(f); err != nil || string(b) == "old" {
			t.Fatalf("%s wasn't updated: %v", f, err)
		}
	}
	if err := os.WriteFile(filepath.Join(mod, "main.js"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	Refresh()
	if b, _ := os.ReadFile(filepath.Join(mod, "main.js")); string(b) != "mine" {
		t.Fatal("replaced an edited panel")
	}

	// A refresh neither waits for a running removal nor restores its files.
	entry := filepath.Join(tui, "herdr-plugin.toml")
	unlock, err := desktop.LockBundle(tui)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	Refresh()
	_, during := os.Stat(entry)
	unlock()
	if !os.IsNotExist(during) {
		t.Fatal("restored a file during a removal")
	}
	Refresh()
	if _, err := os.Stat(entry); err != nil {
		t.Fatal("a deleted file stayed away", err)
	}
}

func TestAnOpenPanelNoticesAnUpdate(t *testing.T) {
	name := filepath.Join(t.TempDir(), "takt.exe")
	if err := os.WriteFile(name, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := watchProgram(name)
	if p.updated() {
		t.Fatal("updated without an update")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if p.updated() {
		t.Fatal("switches to a program that isn't there")
	}
	if err := os.WriteFile(name, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, time.Time{}, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !p.updated() {
		t.Fatal("missed the update")
	}
	if got := strings.Join(panelArgs("takt", "fleet", true), " "); got != "takt panel --demo fleet" {
		t.Fatal(got)
	}
}
