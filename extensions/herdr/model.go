// Package panel shares a presentation model between the terminal and Herdr
// desktop. Only fields actually drawn by the panel cross the Core connection.
package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

	"takt.now/takt/internal/accounts"
	"takt.now/takt/internal/coord"
	"takt.now/takt/internal/model"
)

type snapshot struct {
	Permissions  []accounts.Permission `json:"permissions,omitempty"`
	Admin        bool                  `json:"admin,omitempty"`
	PanelActions bool                  `json:"panel_actions,omitempty"`
	Log          []row                 `json:"log,omitempty"`
	Taught       bool                  `json:"taught,omitempty"`
	Started      bool                  `json:"started,omitempty"` // an agent ran a job: the first steps are done
	PendingPairs int                   `json:"pending_pairs,omitempty"`
	Draining     bool                  `json:"draining,omitempty"`
	GitFix       string                `json:"git_fix,omitempty"`
	OtherFleets  []string              `json:"other_fleets,omitempty"`
	Wait         string                `json:"wait,omitempty"`
	View         string                `json:"view"`
	Summary      string                `json:"summary"`
	Rows         []row                 `json:"rows"`
	Empty        string                `json:"empty,omitempty"`
	Demo         bool                  `json:"demo,omitempty"`
}

// jobDetails is an allowlist, separate from model.Job. Free-form exit and
// attachment reasons can contain a command, working directory or secret name.
type jobDetails struct {
	HasCommand  bool     `json:"has_command,omitempty"`
	RequestedBy string   `json:"requested_by,omitempty"`
	Submitter   string   `json:"submitter,omitempty"`
	Project     string   `json:"project,omitempty"`
	Features    []string `json:"features,omitempty"`
	VM          string   `json:"vm,omitempty"`
	Pin         string   `json:"pin,omitempty"`
	Step        string   `json:"step,omitempty"`
	Shares      string   `json:"shares,omitempty"`
	Requeues    int      `json:"requeues,omitempty"`
	Cores       int      `json:"cores,omitempty"`
	AskedCores  int      `json:"asked_cores,omitempty"`
	Memory      int      `json:"memory,omitempty"`
	GPU         int      `json:"gpu,omitempty"`
	PeakMemory  int      `json:"peak_mem_mb,omitempty"`
	PeakGPU     int      `json:"peak_gpu_mem_mb,omitempty"`
	AverageCPU  float64  `json:"avg_cpu_cores,omitempty"`
	Created     int64    `json:"created,omitempty"`
	Started     int64    `json:"started,omitempty"`
	Ended       int64    `json:"ended,omitempty"`
	Sizing      string   `json:"sizing,omitempty"`
	Clamp       string   `json:"clamp,omitempty"`
}

type row struct {
	Job         *jobDetails   `json:"job,omitempty"`
	Tags        []string      `json:"tags,omitempty"`
	ExitCode    int           `json:"exit_code,omitempty"`
	Retryable   bool          `json:"retryable,omitempty"`
	Group       int           `json:"group,omitempty"`
	Who         string        `json:"who,omitempty"`
	MeasuredCPU bool          `json:"measured_cpu,omitempty"`
	MeasuredMem bool          `json:"measured_mem,omitempty"`
	ID          string        `json:"id,omitempty"`
	At          int64         `json:"at,omitempty"`
	Host        *machinePanel `json:"host,omitempty"`
	Facts       []string      `json:"facts,omitempty"`
	Kind        string        `json:"kind,omitempty"`
	Machine     string        `json:"machine,omitempty"`
	Priority    string        `json:"priority,omitempty"`
	CPU         float64       `json:"cpu,omitempty"`
	Memory      int           `json:"memory,omitempty"`
	Cores       int           `json:"cores,omitempty"`
	TotalMB     int           `json:"total_mb,omitempty"`

	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	// Name is an account's own name, apart from its plan, so a panel can
	// offer to change it.
	Name      string   `json:"name,omitempty"`
	Detail    string   `json:"detail,omitempty"`
	Hint      string   `json:"hint,omitempty"`
	Badge     string   `json:"badge,omitempty"`
	Highlight bool     `json:"highlight,omitempty"`
	WaitShort string   `json:"wait_short,omitempty"`
	Warning   string   `json:"warning,omitempty"`
	Stats     []stat   `json:"stats,omitempty"`
	Credits   *float64 `json:"credits,omitempty"`
	Meters    []meter  `json:"meters,omitempty"`
	Provider  string   `json:"provider,omitempty"`
	Account   string   `json:"account,omitempty"`
	Switch    bool     `json:"switch,omitempty"`
	Reauth    bool     `json:"reauth,omitempty"`
	Auto      *bool    `json:"auto,omitempty"`
	Impact    string   `json:"impact,omitempty"`
}
type meter struct {
	Markers []marker `json:"markers,omitempty"`
	Name    string   `json:"name"`
	Used    float64  `json:"used"`
	Hint    string   `json:"hint,omitempty"`
	Tooltip string   `json:"tooltip,omitempty"`
}

type marker struct {
	Name string  `json:"name"`
	Used float64 `json:"used"`
}

// Only the presentation combines windows. Each model retains its own limit
// and reset time in account records and switching decisions.
func groupWindows(meters []meter) []meter {
	bases := map[string]*meter{}
	for i := range meters {
		base, _, _ := strings.Cut(meters[i].Name, " (")
		switch base {
		case "Session", "Weekly", "Monthly", "Daily":
			meters[i].Name = base
			bases[base] = &meters[i]
		}
	}
	hidden := make([]bool, len(meters))
	for i, m := range meters {
		index := strings.LastIndexByte(m.Name, ' ')
		if index <= 0 {
			continue
		}
		if base := bases[m.Name[index+1:]]; base != nil {
			model := m.Name[:index]
			base.Markers = append(base.Markers, marker{model, m.Used})
			base.Tooltip = join(base.Tooltip, fmt.Sprintf("%s %.1f%%", model, m.Used), m.Tooltip)
			hidden[i] = true
		}
	}
	var out []meter
	for i, m := range meters {
		if !hidden[i] {
			out = append(out, m)
		}
	}
	return out
}

func load(ctx context.Context, stateDir, view string, demo bool) (snapshot, error) {
	now := time.Now()
	if view == "fleet" {
		if demo {
			return sampleFleet(now), nil
		}
		client := coord.NewClient(stateDir)
		st, err := client.Status(ctx)
		if err != nil {
			return snapshot{}, fmt.Errorf("coordinator unavailable, check takt status")
		}
		s := fleet(st, now)
		s.Admin = !client.Remote() || st.Admin
		s.PanelActions = s.Admin && st.PanelActions
		return s, nil
	}
	if view == "accounts" {
		var a accounts.Snapshot
		var err error
		if demo {
			err = json.Unmarshal(sampleAccountData(now), &a)
		} else {
			a, err = accounts.List(ctx, false)
		}
		if err != nil {
			return snapshot{}, fmt.Errorf("could not load accounts, check takt accounts")
		}
		return accountRows(a, now, demo), nil
	}
	return snapshot{}, fmt.Errorf("unknown view %q", view)
}

func accountRows(data accounts.Snapshot, now time.Time, demo bool) snapshot {
	s := snapshot{View: "accounts", Demo: demo, Rows: []row{}}
	if !demo {
		s.Permissions = data.Permissions
	}
	providers := 0
	for _, p := range data.Providers {
		first := len(s.Rows)
		for _, a := range p.Accounts {
			// Every signed-in agent has a row. One without a measurement
			// says why on a quiet line, where the others show a reading's age.
			measured := len(a.Windows) > 0 || a.Credits != nil
			if !measured && !a.Reauth && !a.SignedIn {
				continue
			}
			if len(s.Rows) == first {
				providers++
			}
			active := a.ID == p.Active
			r := row{Title: clean(p.Name), Provider: p.ID, Account: a.ID, Name: clean(a.Name), Subtitle: join(a.Name, a.Plan), Warning: clean(a.Warning), Impact: clean(p.Impact)}
			r.Credits = a.Credits
			r.Reauth = a.Reauth && !demo
			if active {
				r.Badge = "Selected"
				r.Highlight = true
			}
			if p.Switchable && len(p.Accounts) > 1 && !demo {
				r.Switch = !active && !a.Reauth
				if len(s.Rows) == first && p.AutoSupported {
					r.Auto = &p.Auto
				}
			}
			if a.Stale && a.Updated == "" && r.Warning == "" {
				r.Warning = "Last known limits"
			}
			for _, w := range a.Windows {
				m := meter{Name: clean(w.Name), Used: math.Max(0, math.Min(w.Used, 100))}
				if reset, err := time.Parse(time.RFC3339, w.Reset); err == nil {
					m.Hint = "Due"
					if reset.After(now) {
						m.Hint = duration(reset.Sub(now))
					}
					m.Tooltip = "Resets " + reset.Local().Format("Mon 2 Jan 15:04 MST")
				}
				r.Meters = append(r.Meters, m)
			}
			r.Meters = groupWindows(r.Meters)
			if t, err := time.Parse(time.RFC3339, a.Updated); err == nil {
				if a.Stale {
					r.Detail = "Updated " + duration(now.Sub(t)) + " ago"
					if r.Warning == accounts.SavedLimits {
						r.Warning = ""
					}
					if now.Before(t) {
						r.Detail = "Check the host clock"
					}
				}
				for j := range r.Meters {
					m := &r.Meters[j]
					m.Tooltip = join(m.Tooltip, "Updated "+duration(now.Sub(t))+" ago")
				}
			}
			if !measured && !a.Reauth {
				r.Detail, r.Warning = join("No measurement", r.Warning), ""
			}
			s.Rows = append(s.Rows, r)
		}
	}
	s.Summary = join(count(len(s.Rows), "account"), count(providers, "provider"))
	if len(s.Rows) == 0 {
		s.Empty = "No usage readings yet. Run takt accounts on this host to check your accounts."
	}
	return s
}

func rate(b int64) string {
	if b < 1024 {
		return fmt.Sprintf("%d B/s", b)
	}
	if b < 1024*1024 {
		return fmt.Sprintf("%.0f K/s", float64(b)/1024)
	}
	if b < 1024*1024*1024 {
		return fmt.Sprintf("%.1f M/s", float64(b)/(1024*1024))
	}
	return fmt.Sprintf("%.1f G/s", float64(b)/(1024*1024*1024))
}

// Keep the desktop strip bounded independently of the coordinator's history ring.
type stat struct {
	Name    string   `json:"name"`
	Value   string   `json:"value"`
	Hint    string   `json:"hint,omitempty"`
	Samples [][2]int `json:"samples,omitempty"`
}

func hostStats(m model.Machine) []stat {
	history := m.History[max(0, len(m.History)-20):]
	var stats []stat
	add := func(name, value, hint string, sample func(model.TelemetryPoint) (float64, float64)) {
		v := stat{Name: name, Value: value, Hint: hint}
		if sample != nil {
			for _, p := range history {
				a, b := sample(p)
				v.Samples = append(v.Samples, [2]int{int(math.Round(a)), int(math.Round(b))})
			}
		}
		stats = append(stats, v)
	}
	load := ""
	if m.OS != "windows" {
		load = fmt.Sprintf("load %.1f", m.Load1)
	}
	add("CPU", fmt.Sprintf("%.0f%%", m.CPUUsePct), load, func(p model.TelemetryPoint) (float64, float64) { return p.CPUUser, p.CPUSys })
	if m.MemTotalMB > 0 {
		free := max(0, min(m.MemAvailMB, m.MemTotalMB))
		pressure := ""
		if m.OS == "linux" {
			pressure = fmt.Sprintf("pressure %.1f%%", m.MemPSI)
		} else if m.Telemetry != nil && m.Telemetry.MemPressure != "" {
			pressure = "pressure " + clean(m.Telemetry.MemPressure)
		}
		add("MEM", fmt.Sprintf("%.0f%% · %gG free", 100-100*float64(free)/float64(m.MemTotalMB), math.Round(float64(free)*10/1024)/10), pressure, func(p model.TelemetryPoint) (float64, float64) { return p.MemUsedPct, 0 })
	}
	for i, g := range m.GPUs {
		if !g.UtilKnown {
			continue
		}
		sample := func(p model.TelemetryPoint) (float64, float64) { return p.GPUUtil, 0 }
		if i != 0 {
			sample = nil
		}
		hint := "shared memory"
		if !g.Shared && g.MemMB > 0 {
			hint = fmt.Sprintf("%.1f/%.1fG", float64(g.MemUsedMB)/1024, float64(g.MemMB)/1024)
		}
		if g.TempC > 0 {
			hint = join(hint, fmt.Sprintf("%d°C", g.TempC))
		}
		add("GPU", fmt.Sprintf("%d%%", g.UtilPct), hint, sample)
	}
	if t := m.Telemetry; t == nil || !t.DiskIOKnown {
		if m.FreeDiskGB > 0 {
			add("DSK", fmt.Sprintf("%dG free", m.FreeDiskGB), "", nil)
		}
	}
	if t := m.Telemetry; t != nil {
		if t.DiskIOKnown {
			add("DSK", fmt.Sprintf("%dG free", m.FreeDiskGB), join("R "+rate(t.DiskReadBPS), "W "+rate(t.DiskWriteBPS)), func(p model.TelemetryPoint) (float64, float64) {
				return float64(p.DiskReadBPS), float64(p.DiskWriteBPS)
			})
		}
		if t.NetKnown {
			add("NET", "↓ "+rate(t.NetRxBPS), "↑ "+rate(t.NetTxBPS), func(p model.TelemetryPoint) (float64, float64) { return float64(p.NetRxBPS), float64(p.NetTxBPS) })
		}
	}
	return stats
}

func fleet(st model.StatusSummary, now time.Time) snapshot {
	s := snapshot{View: "fleet", Summary: fmt.Sprintf("%s · %d running · %d queued", count(len(st.Machines), "host"), len(st.Running), len(st.Queued)+len(st.Uploads)), Rows: []row{}}
	if st.Draining {
		s.Summary = "Draining · " + s.Summary
	}
	s.Wait = "wait p50 " + fleetDuration(time.Duration(st.MedianSubmitSec*1e9)) + " · p90 " + fleetDuration(time.Duration(st.P90SubmitSec*1e9))
	s.dashboard(st, now)
	hosts := make(map[string]*model.MachineStatus)
	for i := range st.Machines {
		m := &st.Machines[i]
		hosts[m.Name] = m
		state := m.State
		if state == "" {
			state = m.MachineState()
		}
		r := row{Group: model.MachineGroup(state), Host: machinePanelFor(*m), Kind: "machine", Cores: m.Cores, TotalMB: m.MemTotalMB, Title: clean(m.Name), Subtitle: join(m.OS, m.Arch, count(m.RunningJobs, "job")), Badge: clean(state), Highlight: state == model.StateReady}
		if !m.Online && !m.AsleepSince.IsZero() {
			r.At = m.AsleepSince.UnixMilli()
			r.Badge = "Asleep"
			if m.LidClosed {
				r.Badge += " (lid closed)"
			} else if m.WakeFailures >= 3 {
				r.Badge += " · won't wake"
			}
		} else if !m.Online && !m.ShutDownAt.IsZero() && m.WakeFailures >= 3 {
			r.Badge = "Off · won't wake"
		}
		if m.AutoSleep {
			r.Hint = "Auto-sleep"
		}
		if m.InteractiveOn {
			r.Hint = join(r.Hint, "Interactive")
		}
		if m.Online {
			r.Stats = hostStats(m.Machine)
			for _, g := range m.GPUs {
				if g.UtilKnown {
					r.Detail = join(r.Detail, fmt.Sprintf("GPU %d%%", g.UtilPct))
				}
			}
			if m.FreeDiskGB > 0 {
				r.Detail = join(r.Detail, fmt.Sprintf("%dG free disk", m.FreeDiskGB))
			}
			if v := m.Telemetry; v != nil && v.NetKnown {
				r.Detail = join(r.Detail, "↓ "+rate(v.NetRxBPS), "↑ "+rate(v.NetTxBPS))
			}
			r.Meters = []meter{{Name: "CPU", Used: math.Max(0, math.Min(m.CPUUsePct, 100)), Hint: fmt.Sprintf("load %.1f", m.Load1)}}
			if m.MemTotalMB > 0 {
				used := max(0, m.MemTotalMB-m.MemAvailMB)
				r.Meters = append(r.Meters, meter{Name: "RAM", Used: math.Min(100, 100*float64(used)/float64(m.MemTotalMB)), Hint: fmt.Sprintf("%.1fG free", float64(max(0, m.MemAvailMB))/1024)})
			}
		}
		s.Rows = append(s.Rows, r)
	}
	for _, jobs := range [][]model.Job{st.Running, st.Queued} {
		for _, j := range jobs {
			s.Rows = append(s.Rows, jobRow(j, hosts[j.Machine], now))
		}
	}
	// A job whose files are still arriving waits too: it is in the queue,
	// and what it waits for is its own upload.
	for _, u := range st.Uploads {
		s.Rows = append(s.Rows, uploadRow(u, now))
	}
	if len(s.Rows) == 0 {
		s.Empty = "No workers connected. Run takt doctor to check this host."
	}
	return s
}

func requester(by string) string {
	if i := strings.LastIndex(by, "("); i > 0 && strings.HasSuffix(by, ")") {
		by = strings.TrimSpace(by[:i])
	}
	if by == "Claude Code" {
		by = "Claude"
	}
	return by
}

// uploadRow is a queue row for a job that is not submitted yet: it has no
// ID, so no panel offers to open or cancel it.
func uploadRow(u model.Upload, now time.Time) row {
	priority := u.Priority.String()
	r := row{Kind: "queue", Priority: priority, Title: clean(u.Name), Badge: "uploading", WaitShort: u.Progress()}
	r.Who = join(requester(clean(u.RequestedBy)), clean(u.Project))
	r.Warning = clean(model.UploadReason(u))
	r.Subtitle = join(priority, clean(u.Project), r.WaitShort)
	r.Facts = []string{join(clean(u.Project), clean(u.Submitter)), clean(u.RequestedBy)}
	if !u.StartedAt.IsZero() {
		r.Hint = "wait " + fleetDuration(now.Sub(u.StartedAt))
	}
	return r
}

// Keep job fields explicit. Commands, environment and secret names stay on the host.
func jobRow(j model.Job, m *model.MachineStatus, now time.Time) row {
	name := j.Kind
	if name == "" {
		name = j.ID
	}
	r := row{Kind: "job", Machine: clean(j.Machine), Priority: j.Priority.String(), Title: clean(name), Subtitle: join(j.Project, j.Machine, j.VM), Badge: clean(string(j.State)), Highlight: j.State == model.StateRunning}
	r.ID = clean(j.ID)
	r.Job = &jobDetails{
		HasCommand: j.Command != "", RequestedBy: clean(j.RequestedBy), Submitter: clean(j.Submitter), Project: clean(j.Project),
		VM: clean(j.VM), Pin: clean(j.PinMachine), Shares: clean(j.AttachedTo), Requeues: j.Requeues,
		AskedCores: j.AskedCores, PeakMemory: j.PeakMemMB, PeakGPU: j.PeakGPUMemMB, AverageCPU: j.AvgCPUCores,
		Sizing: clean(j.SizingHint), Clamp: clean(j.ClampNote),
	}
	if !j.CreatedAt.IsZero() {
		r.Job.Created = j.CreatedAt.UnixMilli()
	}
	if !j.StartedAt.IsZero() {
		r.Job.Started = j.StartedAt.UnixMilli()
	}
	if !j.EndedAt.IsZero() {
		r.Job.Ended = j.EndedAt.UnixMilli()
	}
	who := requester(r.Job.RequestedBy)
	r.Who = join(who, j.Project)
	r.ExitCode = j.ExitCode
	if j.AttachedTo != "" {
		r.Tags = append(r.Tags, join("attached to "+j.AttachedTo))
	}
	if j.Step != "" && j.State == model.StateRunning {
		r.Job.Step = clean(j.Step)
		r.Tags = append(r.Tags, clean("building "+j.Step))
	}
	if j.VM != "" {
		r.Tags = append(r.Tags, clean(j.VM))
	} else if j.Here || (j.State == model.StateRunning && j.Container == nil && j.SnapshotRef == "") {
		r.Tags = append(r.Tags, "here")
	}
	if j.Here {
		r.Job.Features = append(r.Job.Features, "here")
	}
	for _, f := range j.Needs.Features {
		if strings.HasPrefix(f, "on:") {
			continue
		}
		r.Job.Features = append(r.Job.Features, clean(f))
		if m != nil && (f == m.OS || f == m.Arch || (m.OS == "darwin" && f == "macos")) {
			continue
		}
		if f != j.VM {
			r.Tags = append(r.Tags, clean(f))
		}
	}
	if j.AttachedTo == "" {
		r.Warning = clean(j.WaitReason)
	}
	if m != nil && m.JobsMemPSI[j.ID] >= 1 {
		r.Warning = join(r.Warning, fmt.Sprintf("waiting for memory %.0f%%", m.JobsMemPSI[j.ID]))
	}
	r.Facts = []string{join(j.Project, j.Machine, j.VM), join(j.RequestedBy, j.ID)}
	if usage := j.UsageSummary(); usage != "" {
		r.Facts = append(r.Facts, clean(usage))
	}
	if j.State.Terminal() {
		r.Facts = append(r.Facts, fmt.Sprintf("Exit code · %d", j.ExitCode))
	}
	if j.State == model.StateQueued {
		r.Kind = "queue"
		r.WaitShort = clean(j.WaitShort)
		if !j.CreatedAt.IsZero() {
			r.Hint = "wait " + fleetDuration(now.Sub(j.CreatedAt))
		}
	}
	if j.State == model.StateRunning && !j.StartedAt.IsZero() {
		r.Hint = fleetDuration(now.Sub(j.StartedAt))
	}
	if j.AttachedTo == "" {
		r.CPU = float64(max(1, j.Needs.Cores))
		if j.ReservedCores > 0 {
			r.CPU = float64(j.ReservedCores)
		}
		r.Memory = j.Needs.MemMB
		if j.MemClampMB > 0 {
			r.Memory = j.MemClampMB
		}
		if j.ReservedMemMB > 0 {
			r.Memory = j.ReservedMemMB
		}
		if r.Memory <= 0 {
			r.Memory = 512
		}
		cpu, mem := "reserved", "reserved"
		action := "Reserved"
		if r.Kind == "queue" {
			cpu, mem, action = "asked", "asked", "Asked"
		}
		r.Job.Cores = int(r.CPU)
		r.Job.Memory = r.Memory
		r.Facts = append(r.Facts, fmt.Sprintf("%s · %g cores · %d MB", action, r.CPU, r.Memory))
		if m != nil && j.State == model.StateRunning {
			if m.GPUMemMeasured {
				r.Job.GPU = m.JobsGPUMemMB[j.ID]
			}
			if v, ok := m.JobsCPUCores[j.ID]; ok {
				r.MeasuredCPU = true
				r.CPU = v
				cpu = "used"
			}
			if v, ok := m.JobsMemMB[j.ID]; ok {
				r.MeasuredMem = true
				r.Memory = v
				mem = "used"
			}
		}
		size := fmt.Sprintf("%dM", r.Memory)
		if r.Memory >= 1024 {
			size = fmt.Sprintf("%gG", math.Round(float64(r.Memory)*10/1024)/10)
		}
		cores := fmt.Sprintf("%g cores", math.Round(r.CPU*10)/10)
		if r.CPU == 1 {
			cores = "1 core"
		}
		if r.CPU > 0 && r.CPU < 0.05 {
			cores = "<0.1 cores"
		}
		if cpu == mem {
			r.Detail = join(j.Project, fmt.Sprintf("%s · %s %s", cores, size, mem))
		} else {
			r.Detail = join(j.Project, fmt.Sprintf("%s %s · %s %s", cores, cpu, size, mem))
		}
		r.Subtitle = join(r.Priority, j.Machine, j.VM, r.Hint)
	} else {
		r.Subtitle = join(r.Priority, r.Subtitle, "shared", r.Hint)
	}
	return r
}

// Never let machine names, cwd or a provider response write terminal controls.
func clean(v string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, v))
}
func join(fields ...string) string {
	var nonempty []string
	for _, v := range fields {
		if v = clean(v); v != "" {
			nonempty = append(nonempty, v)
		}
	}
	return strings.Join(nonempty, " · ")
}
func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}
func duration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}
