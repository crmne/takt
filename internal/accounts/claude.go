package accounts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"takt.now/takt/internal/filelock"
)

// Claude Code has no command that prints an account's limits, so Takt asks
// the endpoint Claude Code's own /usage reads, with the sign-in Claude Code
// keeps in the profile's folder, and the one that names the account's plan.
// The token goes into those requests' headers and nowhere else: never into the
// cache, a log or the panel. Takt never refreshes a Claude sign-in: an expired
// one waits for Claude Code to run.
var (
	claudeUsageURL   = "https://api.anthropic.com/api/oauth/usage"
	claudeProfileURL = "https://api.anthropic.com/api/oauth/profile"
)

const planEvery = 5 * time.Minute

// Anthropic refuses frequent checks. A refusal without its own wait keeps
// Takt away this long.
const claudeBackoff = 5 * time.Minute

// limited is a check Takt could not make: the provider asked it to come back
// after a wait, or there is no sign-in here to ask with (a Mac keeps Claude's
// in its keychain). The saved reading still describes the account.
type limited struct{ after time.Duration }

func (limited) Error() string { return "usage could not be checked" }

var claudeTier = regexp.MustCompile(`(?i)max_(\d+)x`)

// claudeLogin is what Takt uses of Claude Code's sign-in file.
type claudeLogin struct {
	Token   string `json:"accessToken"`
	Expires int64  `json:"expiresAt"`
	Renews  int64  `json:"refreshTokenExpiresAt"`
	Plan    string `json:"subscriptionType"`
	Tier    string `json:"rateLimitTier"`
}

// readClaudeLogin returns the zero value when there is no sign-in here to use.
// A Mac keeps it in its keychain, which Takt doesn't open.
func readClaudeLogin(home string) claudeLogin {
	var saved struct {
		OAuth claudeLogin `json:"claudeAiOauth"`
	}
	file, err := os.Open(filepath.Join(home, ".credentials.json"))
	if err != nil {
		return claudeLogin{}
	}
	defer file.Close()
	if json.NewDecoder(io.LimitReader(file, 1<<16)).Decode(&saved) != nil || strings.ContainsAny(saved.OAuth.Token, "\r\n") {
		return claudeLogin{}
	}
	return saved.OAuth
}

func (l claudeLogin) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, unavailable
	}
	req.Header.Set("Authorization", "Bearer "+l.Token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	client := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, unavailable
	}
	return res, nil
}

func claudeLimits(ctx context.Context, home string) (Usage, error) {
	login := readClaudeLogin(home)
	if login.Token == "" {
		return Usage{}, limited{}
	}
	now := time.Now()
	if login.Expires > 0 && !time.UnixMilli(login.Expires).After(now) {
		if login.Renews > 0 && !time.UnixMilli(login.Renews).After(now) {
			return Usage{}, refused
		}
		// Claude Code renews this the next time it runs.
		return Usage{}, limited{}
	}
	res, err := login.get(ctx, claudeUsageURL)
	if err != nil {
		return Usage{}, err
	}
	if res.StatusCode == http.StatusUnauthorized {
		// Claude Code may have renewed the sign-in since Takt read it.
		res.Body.Close()
		renewed := readClaudeLogin(home)
		if renewed.Token == "" || renewed.Token == login.Token {
			return Usage{}, refused
		}
		login = renewed
		if res, err = login.get(ctx, claudeUsageURL); err != nil {
			return Usage{}, err
		}
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return Usage{}, refused
	case http.StatusTooManyRequests:
		wait := claudeBackoff
		if seconds, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && seconds > 0 {
			wait = min(max(time.Duration(seconds)*time.Second, time.Minute), time.Hour)
		}
		return Usage{}, limited{wait}
	default:
		return Usage{}, unavailable
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return Usage{}, unavailable
	}
	u, err := claudeUsage(body)
	if err != nil {
		return Usage{}, err
	}
	u.Plan = claudePlan(login.Plan, login.Tier)
	return u, nil
}

func claudePlan(plan, tier string) string {
	if m := claudeTier.FindStringSubmatch(tier); m != nil {
		return "Max " + m[1] + "x"
	}
	if plan == "" {
		return ""
	}
	return strings.ToUpper(plan[:1]) + plan[1:]
}

// The sign-in file names the plan Claude Code signed in with, and keeps
// naming it after the plan changes. Anthropic names the current one, so ask
// every few minutes and keep its last answer in between.
func (c *cache) nameClaudePlan(ctx context.Context, home string, v *Usage, force bool) {
	now := time.Now()
	age := now.Sub(instant(c.PlanChecked))
	if force || age < 0 || age >= planEvery {
		if plan := askClaudePlan(ctx, home); plan != "" {
			v.Plan, c.PlanChecked = plan, stamp(now)
			return
		}
	}
	if c.PlanChecked != "" && c.Plan != "" {
		v.Plan = c.Plan
	}
}

func askClaudePlan(ctx context.Context, home string) string {
	login := readClaudeLogin(home)
	if login.Token == "" {
		return ""
	}
	res, err := login.get(ctx, claudeProfileURL)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	var answer struct {
		Organization struct {
			Type string `json:"organization_type"`
			Tier string `json:"rate_limit_tier"`
		} `json:"organization"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&answer) != nil {
		return ""
	}
	return display(claudePlan(strings.TrimPrefix(answer.Organization.Type, "claude_"), answer.Organization.Tier))
}

// claudeUsage reads the windows out of the endpoint's answer: the session
// and weekly ones every account has, and the ones a single model draws from.
func claudeUsage(body []byte) (Usage, error) {
	type window struct {
		Used  *float64 `json:"utilization"`
		Reset string   `json:"resets_at"`
	}
	var answer struct {
		Session *window `json:"five_hour"`
		Weekly  *window `json:"seven_day"`
		Limits  []struct {
			Kind    string   `json:"kind"`
			Percent *float64 `json:"percent"`
			Reset   string   `json:"resets_at"`
			Scope   *struct {
				Model *struct {
					ID   string `json:"id"`
					Name string `json:"display_name"`
				} `json:"model"`
			} `json:"scope"`
		} `json:"limits"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return Usage{}, unavailable
	}
	var u Usage
	add := func(name string, used *float64, reset string) {
		if used == nil || *used < 0 || display(name) == "" {
			return
		}
		for _, w := range u.Windows {
			if w.Name == name {
				return
			}
		}
		u.Windows = append(u.Windows, Window{name, min(*used, 100), stamp(instant(reset))})
	}
	if answer.Session != nil {
		add("Session (5-hour)", answer.Session.Used, answer.Session.Reset)
	}
	if answer.Weekly != nil {
		add("Weekly (7-day)", answer.Weekly.Used, answer.Weekly.Reset)
	}
	for _, l := range answer.Limits {
		if l.Scope == nil || l.Scope.Model == nil {
			continue
		}
		model := l.Scope.Model.Name
		if model == "" {
			model = l.Scope.Model.ID
		}
		span := ""
		switch kind := strings.ToLower(l.Kind); {
		case strings.Contains(kind, "month"):
			span = " Monthly"
		case strings.Contains(kind, "week"), strings.Contains(kind, "day"):
			span = " Weekly"
		case strings.Contains(kind, "hour"), strings.Contains(kind, "session"):
			span = " Session"
		}
		add(strings.TrimSpace(model)+span, l.Percent, l.Reset)
	}
	if !u.clean() {
		return Usage{}, fmt.Errorf("%w: no limits in Claude's answer", unavailable)
	}
	return u, nil
}

// Omarchy can hold several Claude sign-ins and moves them between folders.
// Takt asks Anthropic about each from the folder Omarchy keeps it in, and
// saves the answer beside its own readings, so the panel is as current here
// as anywhere else. Omarchy's own record is still read: it is the reading
// shown while Anthropic turns Takt away.
func (s store) omarchyCache(a agent, id string) string {
	return filepath.Join(s.dir(a), "usage-omarchy-"+id+".json")
}

func (s store) refreshOmarchyClaude(ctx context.Context, a agent, force bool) {
	reg, ok := s.omarchyProfiles(a)
	if a.id != "claude" || !ok || os.MkdirAll(s.dir(a), 0700) != nil {
		return
	}
	for _, p := range reg.Accounts {
		home := p.Home
		switch {
		case p.ID == reg.Seated:
			home = s.homeFor(a, profile{})
		case p.Primary:
			home = filepath.Join(s.state, "accounts", "claude", ".primary")
		}
		path := s.omarchyCache(a, p.ID)
		var c cache
		_ = read(path, &c)
		if !filepath.IsAbs(home) || !c.due(time.Now(), force) {
			continue
		}
		unlock, ok := filelock.TryLock(path + ".lock")
		if !ok {
			continue
		}
		c = cache{}
		_ = read(path, &c)
		if c.due(time.Now(), force) {
			probe, cancel := context.WithTimeout(ctx, 8*time.Second)
			v, err := claudeLimits(probe, home)
			if err == nil {
				c.nameClaudePlan(probe, home, &v, force)
			}
			cancel()
			c.checked(v, err, time.Now())
			if ctx.Err() == nil {
				_ = write(path, c)
			}
		}
		unlock()
	}
}
