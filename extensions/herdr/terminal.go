package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/term"
	"takt.now/takt/internal/accounts"
)

var views = []string{"accounts", "fleet"}

func read(ctx context.Context, stateDir, view string, demo bool) (snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	s, err := load(ctx, stateDir, view, demo)
	s.Demo = demo
	return s, err
}

// Run also works over a pipe, where it produces one snapshot and never
// interprets input. This makes it safe to include in a terminal transcript.
func Run(stateDir, view string, demo, asJSON bool) error {
	last, updated, err := run(stateDir, view, demo, asJSON)
	if err == nil && updated != "" {
		// The terminal is as it was again: the new build draws from here.
		return relaunch(updated, panelArgs(os.Args[0], last, demo))
	}
	return err
}

// panelArgs is the command that opened this panel, on the view it shows now.
func panelArgs(name, view string, demo bool) []string {
	args := []string{name, "panel"}
	if demo {
		args = append(args, "--demo")
	}
	return append(args, view)
}

// program watches the takt this panel was started as, which an update
// replaces while the panel stays open.
type program struct {
	path string
	was  os.FileInfo
}

func watchProgram(name string) program {
	path, err := exec.LookPath(name)
	if err != nil {
		return program{}
	}
	fi, err := os.Stat(path)
	if err != nil {
		return program{}
	}
	return program{path, fi}
}

func (p program) updated() bool {
	if p.path == "" {
		return false
	}
	fi, err := os.Stat(p.path)
	return err == nil && (!os.SameFile(p.was, fi) || !fi.ModTime().Equal(p.was.ModTime()))
}

// run draws the panel until it is closed. After an update it returns the
// view it showed and the program to go on with.
func run(stateDir, view string, demo, asJSON bool) (last, newer string, err error) {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	in, out := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	if asJSON || !term.IsTerminal(in) || !term.IsTerminal(out) {
		s, err := read(ctx, stateDir, view, demo)
		if err != nil {
			return "", "", err
		}
		if asJSON {
			return "", "", json.NewEncoder(os.Stdout).Encode(s)
		}
		fmt.Println((&screen{snapshot: s}).render(76, 0, false))
		return "", "", nil
	}
	old, err := term.MakeRaw(in)
	if err != nil {
		return "", "", err
	}
	defer term.Restore(in, old)
	restore, err := prepareOutput(out)
	if err != nil {
		return "", "", err
	}
	defer restore()
	fmt.Print("\x1b[?1049h\x1b[?25l")
	defer fmt.Print("\x1b[0m\x1b[?25h\x1b[?1049l")

	self := watchProgram(os.Args[0])
	var state screen
	state.View = view
	state.Demo = demo
	keys := make(chan byte)
	go readKeys(ctx, os.Stdin, keys)
	type update struct {
		s   snapshot
		err error
	}
	var results chan update
	var stop context.CancelFunc
	var next time.Time
	start := func(args []string) {
		if stop != nil {
			stop()
		}
		work, abort := context.WithTimeout(ctx, 40*time.Second)
		stop = abort
		state.busy = true
		state.changing = len(args) > 0
		state.message = ""
		done := make(chan update, 1)
		results = done
		go func(view string) {
			if len(args) > 0 {
				if err := accounts.Change(args[0], args[1], args[2:]); err != nil {
					done <- update{err: fmt.Errorf("Check takt accounts before retrying")}
					return
				}
			}
			s, err := read(work, stateDir, view, demo)
			done <- update{s, err}
		}(state.View)
	}
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	start(nil)
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	prev := ""
	for {
		w, h, err := term.GetSize(out)
		if err != nil {
			return "", "", err
		}
		text := state.render(w, h, true)
		if text != prev {
			fmt.Print("\x1b[H", strings.ReplaceAll(text, "\n", "\x1b[K\r\n"), "\x1b[J")
			prev = text
		}
		select {
		case <-ctx.Done():
			return "", "", nil
		case k, ok := <-keys:
			if !ok || k == 3 || k == 'q' {
				return "", "", nil
			}
			if state.changing || (k == 'y' && state.pending != nil && !state.canConfirm(w, h)) {
				continue
			}
			if refresh, args := state.key(k); refresh {
				start(args)
			}
		case res := <-results:
			state.busy, state.changing = false, false
			if res.err != nil {
				state.message = res.err.Error()
				// An unavailable host must never leave stale switch buttons.
				state.Rows = nil
				state.Summary = ""
				state.Empty = ""
			} else {
				state.snapshot = res.s
				state.index = min(state.index, max(0, len(res.s.Rows)-1))
			}
			wait := 10 * time.Second
			next = time.Now().Add(wait)
		case <-tick.C:
			if !state.busy && state.pending == nil && time.Now().After(next) {
				if canRelaunch && self.updated() {
					return state.View, self.path, nil
				}
				start(nil)
			}
		}
	}
}

func readKeys(ctx context.Context, in io.Reader, keys chan<- byte) {
	defer close(keys)
	var buf [64]byte
	arrow := false
	for {
		n, err := in.Read(buf[:])
		if err != nil {
			return
		}
		for _, k := range buf[:n] {
			if arrow {
				arrow = false
				switch k {
				case 'A':
					k = 'k'
				case 'B':
					k = 'j'
				case 'D':
					k = 'h'
				case 'C':
					k = 'l'
				default:
					continue
				}
			} else if k == '[' {
				arrow = true
				continue
			}
			select {
			case keys <- k:
			case <-ctx.Done():
				return
			}
		}
	}
}

type confirm struct {
	text string
	args []string
}
type screen struct {
	snapshot
	index          int
	message        string
	busy, changing bool
	pending        *confirm
}

func (s *screen) key(k byte) (refresh bool, args []string) {
	if s.pending != nil {
		if k == 'y' {
			args = s.pending.args
			refresh = true
		}
		s.pending = nil
		return
	}
	switch k {
	case '1', '2', 'h', 'l', '\t':
		i := 0
		for views[i] != s.View {
			i++
		}
		switch k {
		case 'h':
			i = (i + len(views) - 1) % len(views)
		case 'l', '\t':
			i = (i + 1) % len(views)
		default:
			i = int(k - '1')
		}
		s.snapshot = snapshot{View: views[i], Demo: s.Demo}
		s.index = 0
		return true, nil
	case 'r':
		return !s.busy, nil
	case 'j':
		if s.index+1 < len(s.Rows) {
			s.index++
		}
	case 'k':
		if s.index > 0 {
			s.index--
		}
	case '\r', '\n', 'a':
		if s.busy || s.Demo || s.View != "accounts" || len(s.Rows) == 0 {
			return
		}
		r := s.Rows[s.index]
		if k == 'a' && r.Auto != nil {
			mode := "on"
			if *r.Auto {
				mode = "off"
			}
			s.pending = &confirm{join("Turn "+r.Title+" auto switch "+mode+"?", r.Impact), []string{"auto", r.Provider, mode}}
		} else if k != 'a' && r.Switch {
			s.pending = &confirm{join("Use "+r.Title+" "+r.Subtitle+"?", r.Impact), []string{"use", r.Provider, r.Account}}
		}
	}
	return
}

// Never accept a hidden confirmation when a pane is narrowed mid-action.
func (s *screen) canConfirm(w, h int) bool {
	return w >= 28 && h >= 8 && len(wrap(s.pending.text, w-2))+4 < h
}

func (s *screen) render(w, h int, interactive bool) string {
	if interactive && (w < 28 || h < 8) {
		return "Resize · q to close"
	}
	w = max(26, w-2)
	color := interactive && os.Getenv("NO_COLOR") == ""
	style := func(code, v string) string {
		if color {
			return "\x1b[" + code + "m" + v + "\x1b[0m"
		}
		return v
	}
	muted := func(v string) string { return style("2", v) }
	pair := func(a, b string, highlight bool) string {
		room := w - width(b) - 1
		left := trim(a, max(room, 1))
		b = trim(b, w-1)
		right := style("2", b)
		if highlight {
			right = style("32", b)
		}
		return style("1", left) + strings.Repeat(" ", max(0, w-width(left)-width(b))) + right
	}
	brand := "TAKT"
	if s.Demo {
		brand += " · demo"
	}
	if s.busy {
		brand += " …"
	}
	summary := trim(s.Summary, w-width(brand)-1)
	header := pair(brand, summary, false)
	var tabs []string
	for i, name := range views {
		label := []string{"Accounts", "Fleet"}[i]
		if w >= 32 {
			label = fmt.Sprint(i+1, " ", label)
		}
		if name == s.View {
			label = style("1;36", label)
		} else {
			label = muted(label)
		}
		tabs = append(tabs, label)
	}
	lines := []string{header, strings.Join(tabs, "  "), muted(strings.Repeat("─", w))}
	body := []string{}
	start, end := 0, 0
	for i, r := range s.Rows {
		focused := interactive && i == s.index
		if focused {
			start = len(body)
		}
		marker := "  "
		if focused {
			marker = "› "
		}
		badge := r.Badge
		if r.Switch {
			badge = "Switch"
		}
		body = append(body, pair(marker+r.Title, badge, r.Highlight))
		sub := r.Subtitle
		if r.Auto != nil {
			auto := "off"
			if *r.Auto {
				auto = "on"
			}
			sub = join(sub, "Auto "+auto)
		}
		if sub != "" {
			body = append(body, muted("  "+trim(sub, w-2)))
		}
		if r.Credits != nil {
			body = append(body, "  "+accounts.Thousands(int64(*r.Credits))+" credits left")
		}
		for _, m := range r.Meters {
			labelWidth := min(12, w/4)
			hintWidth := min(9, w/4)
			hint := trim(m.Hint, hintWidth)
			label := trim(m.Name, labelWidth)
			barWidth := w - 2 - labelWidth - 1 - 6 - hintWidth
			filled := max(0, min(barWidth, int(m.Used*float64(barWidth)/100+0.5)))
			tint := "36"
			if m.Used >= 90 {
				tint = "33"
			}
			bar := style(tint, strings.Repeat("━", filled)) + muted(strings.Repeat("─", barWidth-filled))
			if len(m.Markers) > 0 && barWidth > 0 {
				cells := []rune(strings.Repeat("━", filled) + strings.Repeat("─", barWidth-filled))
				for _, tick := range m.Markers {
					cells[min(barWidth-1, int(tick.Used*float64(barWidth)/100))] = '┃'
				}
				bar = style(tint, string(cells[:filled])) + muted(string(cells[filled:]))
			}
			body = append(body, "  "+label+strings.Repeat(" ", labelWidth-width(label)+1)+bar+fmt.Sprintf(" %3.0f%% ", m.Used)+muted(strings.Repeat(" ", hintWidth-width(hint))+hint))
			for _, tick := range m.Markers {
				body = append(body, muted("  "+trim(fmt.Sprintf("┃ %s %.1f%%", tick.Name, tick.Used), w-2)))
			}
		}
		if r.Detail != "" {
			body = append(body, muted("  "+trim(r.Detail, w-2)))
		}
		if r.Warning != "" {
			body = append(body, style("33", "  "+trim(r.Warning, w-2)))
		}
		if focused {
			end = len(body)
		}
		body = append(body, "")
	}
	if s.Empty != "" {
		body = append(body, wrap(s.Empty, w)...)
	}
	if s.message != "" {
		body = append(body, wrap(s.message, w)...)
	}
	if !interactive {
		return strings.Join(append(lines, body...), "\n")
	}
	footer := []string{muted(trim("q quit · ↑↓ rows · 1–2 views · r refresh", w))}
	if s.changing {
		footer = []string{"Updating account…"}
	}
	if s.pending != nil {
		footer = append(wrap(s.pending.text, w), style("1;33", "y confirm · n cancel"))
	} else if !s.busy && len(s.Rows) > 0 {
		r := s.Rows[s.index]
		var hints []string
		if r.Switch {
			hints = append(hints, "Enter switch")
		}
		if r.Auto != nil {
			hints = append(hints, "a auto switch")
		}
		if len(hints) > 0 {
			footer = append([]string{style("36", trim(join(hints...), w))}, footer...)
		}
	}
	if len(footer)+len(lines) >= h {
		return "Resize to read confirmation"
	}
	height := h - len(lines) - len(footer)
	offset := min(start, max(0, end-height))
	lines = append(lines, body[offset:min(len(body), offset+height)]...)
	for len(lines)+len(footer) < h {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	return " " + strings.Join(lines, "\n ")
}

func wrap(s string, w int) []string {
	var out []string
	var line string
	for _, word := range strings.Fields(s) {
		if width(line)+1+width(word) > w && line != "" {
			out = append(out, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		for width(word) > w {
			cut := 0
			remaining := w
			for _, r := range word {
				remaining -= cells(r)
				if remaining < 0 {
					break
				}
				cut += utf8.RuneLen(r)
			}
			out = append(out, word[:cut])
			word = word[cut:]
		}
		line += word
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func cells(r rune) int {
	if unicode.Is(unicode.Mn, r) {
		return 0
	}
	if unicode.In(r, unicode.Han, unicode.Hangul, unicode.Hiragana, unicode.Katakana) || r >= 0x1f300 {
		return 2
	}
	return 1
}
func width(v string) int {
	n := 0
	for _, r := range v {
		n += cells(r)
	}
	return n
}
func trim(v string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(v) <= n && width(v) <= n {
		return v
	}
	for i, r := range v {
		n -= cells(r)
		if n < 1 {
			return v[:i] + "…"
		}
	}
	return v
}
