package accounts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Usage probes run the agent's own account commands outside the checkout.
// They don't read login databases or OAuth tokens, invoke a model, pass an
// agent prompt, or leave subprocess responses in the panel's logs. Claude
// Code is the exception: it has no such command, so its probe reads the
// profile's own sign-in and asks Anthropic (claude.go).
var unavailable = errors.New("usage unavailable")

// refused: the provider turned this sign-in away and the agent could not renew
// it, so a person has to sign in again.
var refused = errors.New("sign-in refused")

// A probe gets this long. One that found Codex's sign-in refused gets
// renewTime more, whatever its caller waits for: a renewal replaces the saved
// sign-in, and one cut off halfway can lose it. Panels give up after 30 s.
const (
	probeTime = 8 * time.Second
	renewTime = 15 * time.Second
)

func cli(ctx context.Context, s store, a agent, p profile, args ...string) (*exec.Cmd, error) {
	name := a.id
	if p.Bin != "" {
		if s.checkLauncher(p.Bin) != nil {
			return nil, unavailable
		}
		name = p.Bin
	}
	path, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(path) {
		return nil, unavailable
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = s.home
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "TAKT_ACCOUNT_PROBE=1")
	// An ambient Codex login belongs to the primary profile. Reusing it for
	// every probe could report one subscription's limits for all profiles.
	if a.id == "codex" && p.ID != "primary" {
		cmd.Env = slices.DeleteFunc(cmd.Env, func(pair string) bool {
			key, _, _ := strings.Cut(pair, "=")
			return strings.EqualFold(key, "CODEX_ACCESS_TOKEN")
		})
	}
	if a.env != "" && p.Bin == "" {
		cmd.Env = append(cmd.Env, a.env+"="+s.homeFor(a, p))
	}
	return cmd, nil
}

func (s store) probe(ctx context.Context, a agent, p profile) (Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTime)
	defer cancel()
	switch a.id {
	case "claude":
		if p.Bin != "" {
			return Usage{}, unavailable
		}
		return claudeLimits(ctx, s.homeFor(a, p))
	case "codex":
		// Avoid starting app-server (and its plugin sync) just because a
		// binary exists on PATH. Only check for the existence of the native
		// files. Alternative credential stores are configured in config.toml.
		if p.Bin == "" {
			home := s.homeFor(a, p)
			_, auth := os.Stat(filepath.Join(home, "auth.json"))
			_, config := os.Stat(filepath.Join(home, "config.toml"))
			_, env := os.LookupEnv("CODEX_ACCESS_TOKEN")
			if auth != nil && config != nil && !(p.ID == "primary" && env) {
				return Usage{}, unavailable
			}
		}
		run, stop := context.WithCancel(context.WithoutCancel(ctx))
		defer stop()
		expire := context.AfterFunc(ctx, stop)
		cmd, err := cli(run, s, a, p, "-s", "read-only", "-a", "on-request", "app-server")
		if err != nil {
			return Usage{}, unavailable
		}
		return codex(run, cmd, func() bool {
			if !expire() {
				return false
			}
			time.AfterFunc(renewTime, stop)
			return true
		})
	case "agy":
		// A signed-out Antigravity can try opening a browser, even without
		// stdin. Check login before asking for usage.
		status, err := cli(ctx, s, a, p, "login", "--status")
		if err != nil || status.Run() != nil {
			return Usage{}, unavailable
		}
		fallthrough
	case "grok":
		cmd, err := cli(ctx, s, a, p, "usage", "--json")
		if err != nil {
			return Usage{}, unavailable
		}
		var output bounded
		cmd.Stdout = &output
		if cmd.Run() != nil {
			return Usage{}, unavailable
		}
		if a.id == "grok" {
			return grokLimits(output.buf.Bytes())
		}
		return antigravity(output.buf.Bytes())
	}
	return Usage{}, unavailable
}

type bounded struct{ buf bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 1<<20 {
		return 0, unavailable
	}
	return b.buf.Write(p)
}

// Codex uses a newline-delimited RPC stream. Match the response ID rather
// than treating background notifications as the answer. Close just the
// short-lived app-server we started, even on timeout or a malformed frame.
//
// OpenAI turns the saved sign-in away when its plan changes. Codex can renew
// it, but reading limits never does, so ask for the account with a renewal and
// read the limits again. extend allows for the time that takes, or says there
// is none left.
func codex(ctx context.Context, cmd *exec.Cmd, extend func() bool) (Usage, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return Usage{}, unavailable
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Usage{}, unavailable
	}
	defer out.Close()
	// A launcher may have handed its output handle to a child process.
	// Closing the read end bounds Scan even if that child outlives the launcher.
	stop := context.AfterFunc(ctx, func() { _ = out.Close() })
	defer stop()
	if cmd.Start() != nil {
		return Usage{}, unavailable
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	scan := bufio.NewScanner(io.LimitReader(out, 4<<20))
	scan.Buffer(nil, 1<<20)
	request := func(id int, frame string) (json.RawMessage, error) {
		if _, err := fmt.Fprintln(in, frame); err != nil {
			return nil, unavailable
		}
		for scan.Scan() {
			var reply struct {
				ID     int
				Result json.RawMessage
				Error  struct{ Message string }
			}
			if json.Unmarshal(scan.Bytes(), &reply) == nil && reply.ID == id {
				if strings.Contains(reply.Error.Message, "failed: 401 ") {
					return nil, refused
				}
				if len(reply.Result) == 0 {
					return nil, unavailable
				}
				return reply.Result, nil
			}
		}
		return nil, unavailable
	}
	if _, err := request(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"takt","version":"1"}}}`); err != nil {
		return Usage{}, err
	}
	b, err := request(2, `{"method":"initialized"}
{"id":2,"method":"account/rateLimits/read"}`)
	if errors.Is(err, refused) {
		if !extend() {
			return Usage{}, unavailable
		}
		// Its answer says little across Codex versions. The next one decides.
		_, _ = request(3, `{"id":3,"method":"account/read","params":{"refreshToken":true}}`)
		b, err = request(4, `{"id":4,"method":"account/rateLimits/read"}`)
	}
	if err != nil {
		return Usage{}, err
	}
	return codexLimits(b)
}

type codexWindow struct {
	Used    *float64 `json:"usedPercent"`
	Minutes int      `json:"windowDurationMins"`
	Reset   int64    `json:"resetsAt"`
}

func grokLimits(b []byte) (Usage, error) {
	var x struct {
		Status, Plan, Period, ResetsAt string
		UsedPercent                    *float64
	}
	if json.Unmarshal(b, &x) != nil || x.Status != "ok" || x.UsedPercent == nil {
		return Usage{}, unavailable
	}
	name := map[string]string{"daily": "Daily", "weekly": "Weekly", "monthly": "Monthly", "session": "Session"}[strings.ToLower(x.Period)]
	if name == "" {
		name = "Plan"
	}
	u := Usage{Plan: x.Plan, Windows: []Window{{name, *x.UsedPercent, x.ResetsAt}}}
	if !u.clean() {
		return Usage{}, unavailable
	}
	return u, nil
}

type bucket struct {
	Credits *struct {
		Unlimited bool
		Balance   json.RawMessage
	}
	PlanType           string
	Primary, Secondary *codexWindow
	IndividualLimit    *struct {
		Limit, Used, RemainingPercent *float64
		ResetsAt                      int64
	}
}

func codexLimits(b []byte) (Usage, error) {
	var response struct {
		RateLimits          bucket
		RateLimitsByLimitID map[string]bucket
	}
	if json.Unmarshal(b, &response) != nil {
		return Usage{}, unavailable
	}
	x := response.RateLimits
	if main, ok := response.RateLimitsByLimitID["codex"]; ok {
		if main.PlanType == "" {
			main.PlanType = x.PlanType
		}
		if main.IndividualLimit == nil {
			main.IndividualLimit = x.IndividualLimit
		}
		if main.Credits == nil {
			main.Credits = x.Credits
		}
		x = main
	}
	u := Usage{Plan: x.PlanType}
	if c := x.Credits; c != nil && !c.Unlimited {
		// Codex can send a decimal string or a JSON number.
		var amount json.Number
		if json.Unmarshal(c.Balance, &amount) == nil {
			if n, err := strconv.ParseFloat(amount.String(), 64); err == nil && n >= 0 {
				u.Credits = &n
			}
		}
	}
	for _, w := range []*codexWindow{x.Primary, x.Secondary} {
		if w == nil || w.Used == nil {
			continue
		}
		name := "Session"
		switch w.Minutes {
		case 24 * 60:
			name = "Daily"
		case 7 * 24 * 60:
			name = "Weekly"
		case 30 * 24 * 60:
			name = "Monthly"
		}
		u.Windows = append(u.Windows, Window{name, *w.Used, unix(w.Reset)})
	}
	if spend := x.IndividualLimit; spend != nil {
		var used float64
		switch {
		case spend.Limit != nil && *spend.Limit > 0 && spend.Used != nil:
			used = *spend.Used / *spend.Limit * 100
		case spend.RemainingPercent != nil:
			used = 100 - *spend.RemainingPercent
		default:
			return u, nil
		}
		u.Windows = append(u.Windows, Window{"Spend limit", used, unix(spend.ResetsAt)})
	}
	return u, nil
}

type quota struct {
	Plan   string
	Groups []struct {
		Name, DisplayName string
		Buckets           []struct {
			ID, Name, Window  string
			Disabled          bool
			RemainingFraction *float64
			Remaining         *float64 `json:"remaining_fraction"`
			ResetTime         string
			Reset             string `json:"reset_time"`
		}
	}
}

// Accept both direct CLI usage JSON and the command.data envelope used by
// Antigravity's /usage. Absent or disabled buckets can't trigger switching.
func antigravity(b []byte) (Usage, error) {
	var res struct {
		quota
		Status  string
		Command struct{ Data quota }
		Data    quota
	}
	if json.Unmarshal(b, &res) != nil || res.Status != "" && !strings.EqualFold(res.Status, "success") {
		return Usage{}, unavailable
	}
	q := res.quota
	if len(q.Groups) == 0 {
		q = res.Command.Data
	}
	if len(q.Groups) == 0 {
		q = res.Data
	}
	u := Usage{Plan: q.Plan}
	for _, group := range q.Groups {
		for _, w := range group.Buckets {
			remainder := w.RemainingFraction
			if remainder == nil {
				remainder = w.Remaining
			}
			if w.Disabled || remainder == nil {
				continue
			}
			reset := w.ResetTime
			if reset == "" {
				reset = w.Reset
			}
			name := "Session"
			kind := strings.ToLower(w.Window + " " + w.ID + " " + w.Name)
			if strings.Contains(kind, "week") {
				name = "Weekly"
			}
			groupName := strings.ToLower(group.Name + " " + group.DisplayName + " " + w.ID)
			if strings.Contains(groupName, "3p") || strings.Contains(groupName, "claude") || strings.Contains(groupName, "third") {
				name = "Claude/GPT " + name
			}
			u.Windows = append(u.Windows, Window{name, (1 - *remainder) * 100, reset})
		}
	}
	return u, nil
}

func decodeSample(a agent, b []byte) (Usage, error) {
	type limit struct {
		Used  *float64 `json:"used_percentage"`
		Reset int64    `json:"resets_at"`
	}
	var input struct {
		Usage
		Limits map[string]limit `json:"rate_limits"`
	}
	if json.Unmarshal(b, &input) != nil {
		return Usage{}, errors.New("expected a JSON usage record")
	}
	if a.id == "claude" && input.Limits != nil {
		input.Usage = Usage{}
		for _, item := range []struct{ id, name string }{{"five_hour", "Session"}, {"seven_day", "Weekly"}, {"spend_limit", "Spend limit"}} {
			if w := input.Limits[item.id]; w.Used != nil {
				input.Windows = append(input.Windows, Window{item.name, *w.Used, unix(w.Reset)})
			}
		}
	}
	return input.Usage, nil
}
