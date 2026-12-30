package panel

import (
	"fmt"
	"slices"
	"time"

	"takt.now/takt/internal/model"
)

// Only expose the fields used by the dashboard. Job commands, credentials,
// environment, log output and pairing codes stay on the selected machine.
type detailCard struct {
	Title string    `json:"title"`
	Hint  string    `json:"hint,omitempty"`
	Lines []string  `json:"lines,omitempty"`
	Rings []meter   `json:"rings,omitempty"`
	Cores []float64 `json:"cores,omitempty"`
}

func (d *detailCard) ring(name string, used, total int) {
	if total > 0 {
		d.Rings = append(d.Rings, meter{Name: name, Used: 100 * float64(used) / float64(total), Hint: fmt.Sprintf("%.1fG", float64(used)/1024)})
	}
}

type machinePanel struct {
	VRAM        []model.VRAMBar `json:"vram,omitempty"`
	Busy        float64         `json:"busy"`
	Free        int             `json:"free"`
	ReservedCPU int             `json:"reserved_cpu,omitempty"`
	ReservedMem int             `json:"reserved_mem,omitempty"`
	CPULive     bool            `json:"cpu_live,omitempty"`
	MemLive     bool            `json:"mem_live,omitempty"`
	CPUPressure float64         `json:"cpu_pressure,omitempty"`

	OS          string             `json:"os"`
	Budget      int                `json:"budget,omitempty"`
	Pressure    []string           `json:"pressure,omitempty"`
	Online      bool               `json:"online"`
	Coordinator bool               `json:"coordinator"`
	Paused      bool               `json:"paused"`
	Overflow    bool               `json:"overflow,omitempty"`
	Interactive bool               `json:"interactive"`
	AutoSleep   bool               `json:"auto_sleep"`
	Submit      bool               `json:"submit"`
	SleepBlock  string             `json:"sleep_block,omitempty"`
	CanWake     bool               `json:"can_wake,omitempty"`
	Upgrade     string             `json:"upgrade,omitempty"`
	Needs       []string           `json:"needs,omitempty"`
	Readiness   []string           `json:"readiness,omitempty"`
	Metrics     []detailCard       `json:"metrics,omitempty"`
	Runs        []model.Capability `json:"runs,omitempty"`
	KeepCores   int                `json:"keep_cores"`
	KeepMem     int                `json:"keep_mem"`
	SleepAfter  int                `json:"sleep_after"`
}

func machinePanelFor(m model.MachineStatus) *machinePanel {
	off := !m.Online && !m.ShutDownAt.IsZero() && m.Power != nil && m.Power.Wakeable && m.Power.MAC != ""
	p := &machinePanel{
		Upgrade: clean(m.Upgrade), Online: m.Online, Coordinator: m.Coordinator, Paused: m.Paused() || m.Draining(), Overflow: m.CommandPower,
		Interactive: m.InteractiveOn, AutoSleep: m.AutoSleep, Submit: !m.SubmitOff,
		SleepBlock: clean(m.SleepWhyNot), CanWake: !m.Coordinator && !m.Online &&
			(m.CommandPower || m.MachineState() == model.StateAsleep || off) && !m.LidClosed && !m.WontWake(),
		KeepCores: m.KeepCores, KeepMem: m.KeepMemMB, SleepAfter: m.SleepAfterSec, Runs: m.Runs,
	}
	p.OS = map[string]string{"darwin": "macOS", "linux": "Linux", "windows": "Windows"}[m.OS]
	p.VRAM = m.VRAM
	// Older coordinators may append pooled reservations to the NVIDIA
	// readings. Keep their headroom and recover other cards from telemetry.
	if m.Online && (len(m.VRAM) == 0 || m.VRAM[len(m.VRAM)-1].Reserved) {
		p.VRAM = m.VRAMReadings()
		measured := m.VRAM
		for i, bar := range p.VRAM {
			p.VRAM[i].Name = clean(bar.Name)
			if m.GPUs[max(0, bar.Number-1)].Vendor == "nvidia" && len(measured) > 0 && !measured[0].Reserved {
				p.VRAM[i].HeldMB = measured[0].HeldMB
				p.VRAM[i].UsageOnly = false
				measured = measured[1:]
			}
		}
	}
	p.Busy = m.CPUUsePct
	p.Free = m.MemAvailMB
	p.CPULive = m.CPUPSIMeasured
	p.CPUPressure = m.CPUPSI
	p.MemLive = m.MemMeasured
	if m.MemMeasured {
		p.Budget = m.JobsBudgetMB
	}
	if m.InteractiveOn {
		p.ReservedCPU = m.InteractiveCores
		p.ReservedMem = m.InteractiveMemMB
	}
	for _, a := range m.SessionsAtCap {
		p.Pressure = append(p.Pressure, join(a.Agent, a.Project, fmt.Sprintf("waiting for memory %.0f%% · %d/%d MB", a.PSIFull, a.MemMB, a.CapMB)))
	}
	if !m.Online {
		return p
	}
	for _, item := range m.Readiness {
		line := join(item.What, item.Detail, item.Fix)
		if item.Blocking && item.Fix != "" {
			p.Needs = append(p.Needs, line)
		}
		p.Readiness = append(p.Readiness, line)
	}
	cpu := detailCard{Title: "CPU", Hint: fmt.Sprintf("%d cores · %.1f%% used", m.Cores, m.CPUUsePct)}
	mem := detailCard{Title: "Memory", Hint: fmt.Sprintf("%.1fG available / %.1fG", float64(m.MemAvailMB)/1024, float64(m.MemTotalMB)/1024)}
	mem.ring("Memory", max(0, m.MemTotalMB-m.MemAvailMB), m.MemTotalMB)
	disk := detailCard{Title: "Disk", Hint: fmt.Sprintf("%dG free", m.FreeDiskGB)}
	t := m.Telemetry
	if t != nil {
		cpu.Cores = t.PerCorePct
		cpu.Lines = append(cpu.Lines, fmt.Sprintf("User %.1f%% · System %.1f%%", t.CPUUserPct, t.CPUSysPct))
		if m.OS != "windows" {
			cpu.Lines = append(cpu.Lines, fmt.Sprintf("Load %.2f · %.2f · %.2f", m.Load1, t.Load5, t.Load15))
		}
		mem.ring("Swap", t.SwapUsedMB, t.SwapTotalMB)
		if m.OS == "linux" {
			mem.Rings = append(mem.Rings, meter{Name: "PSI", Used: m.MemPSI, Hint: fmt.Sprintf("%.1f%% full", t.MemPSIFull)})
		}
		if t.MemAppsMB > 0 || t.MemCachedMB > 0 {
			mem.Lines = append(mem.Lines, fmt.Sprintf("Apps %.1fG · Cached %.1fG", float64(t.MemAppsMB)/1024, float64(t.MemCachedMB)/1024))
		}
		if t.MemPressure != "" {
			mem.Lines = append(mem.Lines, join(t.MemPressure, t.MemPressureNote))
		}
		disk.ring("Disk", max(0, t.DiskTotalGB-m.FreeDiskGB)*1024, t.DiskTotalGB*1024)
		if t.DiskIOKnown {
			disk.Lines = append(disk.Lines, join("Read "+rate(t.DiskReadBPS), "Write "+rate(t.DiskWriteBPS)))
		}
	}
	p.Metrics = append(p.Metrics, cpu)
	if m.MemTotalMB > 0 {
		p.Metrics = append(p.Metrics, mem)
	}
	for _, g := range m.GPUs {
		card := detailCard{Title: "GPU", Hint: clean(g.Model)}
		if g.UtilKnown {
			card.Rings = append(card.Rings, meter{Name: "Load", Used: float64(g.UtilPct)})
		}
		if !g.Shared {
			card.ring("VRAM", g.MemUsedMB, g.MemMB)
		}
		if g.TempC > 0 {
			card.Lines = append(card.Lines, fmt.Sprintf("%d°C", g.TempC))
		}
		if g.PowerW > 0 {
			card.Lines = append(card.Lines, fmt.Sprintf("%d W", g.PowerW))
		}
		if g.FanPct > 0 {
			card.Lines = append(card.Lines, fmt.Sprintf("Fan %d%%", g.FanPct))
		}
		p.Metrics = append(p.Metrics, card)
	}
	if m.FreeDiskGB > 0 || len(disk.Lines) > 0 {
		p.Metrics = append(p.Metrics, disk)
	}
	if store := m.Storage; store != nil {
		line := func(label string, n uint64) string { return fmt.Sprintf("%s · %.1f GiB", label, float64(n)/(1<<30)) }
		card := detailCard{Title: "Takt storage", Hint: store.At.Local().Format("15:04"), Lines: []string{
			line("Cache disk free", store.FreeBytes),
			line("Reclaimable", store.ReclaimableBytes),
			line("Protected", store.ProtectedBytes),
		}}
		if store.RegistryBytes > 0 {
			card.Lines = append(card.Lines, line("Image registry", store.RegistryBytes))
		}
		p.Metrics = append(p.Metrics, card)
	}
	if t != nil {
		if t.NetKnown {
			p.Metrics = append(p.Metrics, detailCard{Title: "Network", Lines: []string{"↓ " + rate(t.NetRxBPS), "↑ " + rate(t.NetTxBPS)}})
		}
		sensors := detailCard{Title: "Sensors"}
		for _, v := range t.Sensors {
			sensors.Lines = append(sensors.Lines, join(v.Name, fmt.Sprintf("%.1f%s", v.Value, clean(v.Unit))))
		}
		if len(sensors.Lines) > 0 {
			p.Metrics = append(p.Metrics, sensors)
		}
		top := detailCard{Title: "Top CPU"}
		for _, v := range t.TopCPU {
			top.Lines = append(top.Lines, join(v.Name, fmt.Sprintf("%.1f%% · %d MB", v.CPUPct, v.MemMB)))
		}
		if len(top.Lines) > 0 {
			p.Metrics = append(p.Metrics, top)
		}
	}
	return p
}

func (s *snapshot) dashboard(st model.StatusSummary, now time.Time) {
	s.Taught = st.AgentsTaught
	s.Draining = st.Draining
	for _, j := range slices.Concat(st.Running, st.Queued, st.Recent) {
		switch requester(clean(j.RequestedBy)) {
		case "Claude", "Codex", "Antigravity", "Cursor", "Gemini": // the dashboard's agentHarnesses
			s.Started = true
		}
	}
	s.PendingPairs = len(st.Pairs)
	s.GitFix = clean(st.CoordinatorGitFix)
	for _, f := range st.OtherFleets {
		s.OtherFleets = append(s.OtherFleets, clean(f.Say()))
	}
	for _, j := range st.Recent {
		r := jobRow(j, nil, now)
		r.Kind = "recent"
		at := j.EndedAt
		if at.IsZero() {
			at = j.StartedAt
		}
		if at.IsZero() {
			at = j.CreatedAt
		}
		r.At = at.UnixMilli()
		r.Detail = join(j.Project, j.Machine, j.RequestedBy)
		r.Hint = ""
		if !j.StartedAt.IsZero() && j.EndedAt.After(j.StartedAt) {
			r.Hint = fleetDuration(j.EndedAt.Sub(j.StartedAt))
		}
		s.Log = append(s.Log, r)
	}
	for _, e := range st.Events {
		s.Log = append(s.Log, row{Retryable: e.Retryable, Kind: "event", ID: fmt.Sprint(e.ID), Title: join(e.Machine, e.Kind), Detail: clean(e.Text), Badge: "failed", At: e.At.UnixMilli()})
	}
}

// Match fmtDur in the dashboard, including seconds for short jobs.
func fleetDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.0fs", max(0, d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", d/time.Minute, d/time.Second%60)
	}
	return fmt.Sprintf("%dh%02dm", d/time.Hour, d/time.Minute%60)
}
