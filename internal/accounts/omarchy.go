package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Consume Omarchy's display records, never its credential store. If Omarchy
// already manages several logins, it stays the sole owner of their selection.
type usageRecord struct {
	ID, Label, Plan, TierLabel string
	UsageStatusText            string
	Limits                     []struct {
		Title, Label string
		Percent      *float64
		ResetsAt     string
	}
	Active, Stale, LimitsStale bool
	FetchedAt, LimitsFetchedAt int64
	Accounts                   []usageRecord
}

// Do not treat an old reading or a network failure as an expired login.
func (r usageRecord) needsLogin() bool {
	return r.UsageStatusText == "Sign-in expired"
}

func (r usageRecord) meter() cache {
	paused := r.UsageStatusText == "Limits paused"
	c := cache{Failed: paused || r.Stale || r.LimitsStale || r.needsLogin() || r.UsageStatusText == "Waiting for auth"}
	fetched := max(r.FetchedAt, r.LimitsFetchedAt)
	if fetched > 0 {
		c.Updated = stamp(time.UnixMilli(fetched))
		c.Checked = c.Updated
	}
	c.Plan = r.Plan
	if c.Plan == "" {
		c.Plan = r.TierLabel
	}
	for _, limit := range r.Limits {
		// A paused provider can substitute a resetless zero after a window expires.
		if limit.Percent == nil || (paused && *limit.Percent == 0 && limit.ResetsAt == "") {
			continue
		}
		name := limit.Title
		if name == "" {
			name = limit.Label
		}
		c.Windows = append(c.Windows, Window{name, *limit.Percent * 100, limit.ResetsAt})
	}
	if !c.clean() {
		return cache{}
	}
	return c
}

func (s store) omarchyUsage(a agent) (cache, bool) {
	var r usageRecord
	if read(filepath.Join(s.state, "usage", a.id+".json"), &r) != nil || len(r.Accounts) > 1 {
		return cache{}, false
	}
	c := r.meter()
	c.expired = r.needsLogin()
	return c, true
}

type omarchyRegistry struct {
	Active, Seated string
	Accounts       []struct {
		ID, Label, Plan, Home, AccountID, Email string
		Primary                                 bool
	}
}

// A profile label can outlive the account that occupied its home.
// Compare locally without sending either address to the panel.
// A dot after the domain names the same domain, so it is not a mismatch.
func mismatchedLabel(label, email string) bool {
	label, email = strings.TrimRight(label, "."), strings.TrimRight(email, ".")
	return email != "" && strings.Count(label, "@") == 1 && !strings.ContainsAny(label, " <>") && !strings.EqualFold(label, email)
}

func (s store) omarchyProfiles(a agent) (omarchyRegistry, bool) {
	var reg omarchyRegistry
	if a.id != "claude" && a.id != "codex" && a.id != "grok" {
		return reg, false
	}
	if read(filepath.Join(s.state, "accounts", a.id+".json"), &reg) != nil || len(reg.Accounts) < 2 {
		return reg, false
	}
	active := false
	for _, p := range reg.Accounts {
		if !validID.MatchString(p.ID) || p.ID == "next" {
			return reg, false
		}
		if p.ID == reg.Active {
			active = true
		}
		if p.Primary && reg.Seated == "" {
			reg.Seated = p.ID
		}
	}
	return reg, active
}

func (s store) omarchyHome(a agent, r omarchyRegistry, id, home string, primary bool) string {
	if a.id == "claude" {
		if id == r.Seated {
			return ""
		}
		if primary {
			return filepath.Join(s.state, "accounts", "claude", ".primary")
		}
	}
	if primary {
		return ""
	}
	return home
}

// Herdr can start a binary directly, skipping Omarchy's PATH dispatcher.
// Pin the same home as omarchy-agent-account-home. Claude's seated account
// uses the implicit default so it still reads ~/.claude.json. Omarchy can
// defer seating a different login while a running session needs its files.
func (s store) applyOmarchy(a agent, r omarchyRegistry) (string, error) {
	pin := "OMARCHY_AGENT_" + strings.ToUpper(a.id) + "_HOME"
	dir, pinned := os.LookupEnv(pin)
	if explicit := os.Getenv(a.env); explicit != "" {
		dir, pinned = explicit, true
	}
	if dir == s.homeFor(a, profile{}) {
		dir = ""
	}
	for _, p := range r.Accounts {
		home := s.omarchyHome(a, r, p.ID, p.Home, p.Primary)
		if pinned && dir != home || !pinned && p.ID != r.Active {
			continue
		}
		if home != "" {
			if info, err := os.Stat(home); !filepath.IsAbs(home) || err != nil || !info.IsDir() {
				return "", errors.New("missing Omarchy account directory, check omarchy agent account list")
			}
			if err := os.Setenv(a.env, home); err != nil {
				return "", err
			}
		} else if !p.Primary && !(a.id == "claude" && p.ID == r.Seated) {
			return "", errors.New("missing Omarchy account home")
		}
		return p.ID, os.Setenv(pin, home)
	}
	// Explicit, unregistered homes are the caller's choice.
	return "", nil
}

func (s store) omarchy(a agent) (Provider, bool) {
	reg, ok := s.omarchyProfiles(a)
	if !ok {
		return Provider{}, false
	}
	var record usageRecord
	_ = read(filepath.Join(s.state, "usage", a.id+".json"), &record)
	_, err := exec.LookPath("omarchy-agent-account-use")
	login, _ := exec.LookPath("omarchy-agent-account-add")
	view := Provider{ID: a.id, Name: a.name, Active: reg.Active, Switchable: err == nil, Impact: "Changes the Omarchy default for new sessions."}
	if a.id == "claude" {
		view.Impact = "Omarchy may switch running Claude sessions on their next message."
	}
	view.AutoSupported = view.Switchable
	if r, err := s.load(a); err == nil {
		view.Auto = view.AutoSupported && r.OmarchyAuto
	}
	seen := map[string]int{}
	for _, p := range reg.Accounts {
		seen[p.AccountID]++
	}
	for _, profile := range reg.Accounts {
		name := display(profile.Label)
		if name == "" {
			name = profile.ID
		}
		var c cache
		var reauth bool
		for _, x := range record.Accounts {
			if x.ID == profile.ID {
				c = x.meter()
				// Omarchy says this of a registered Codex account whether it was
				// turned away or has no sign-in left. Signing in answers both.
				waiting := a.id == "codex" && x.UsageStatusText == "Waiting for auth"
				reauth = (x.needsLogin() || waiting) && filepath.IsAbs(login)
				break
			}
		}
		// Takt's own answer from Anthropic wins when it is the newer one.
		var own cache
		if a.id == "claude" && read(s.omarchyCache(a, profile.ID), &own) == nil && own.clean() && instant(own.Updated).After(instant(c.Updated)) {
			if own.Plan == "" {
				own.Plan = c.Plan
			}
			c = own
		}
		if c.Plan == "" {
			c.Plan = display(profile.Plan)
		}
		acct := c.account(profile.ID, name, time.Now())
		acct.identity = profile.AccountID
		acct.SignedIn = acct.Plan != ""
		acct.Reauth = reauth
		if reauth {
			acct.Warning = signInAgain
		}
		if profile.AccountID != "" && seen[profile.AccountID] > 1 {
			acct.Warning = "Same sign-in as another profile. Shares its limits."
		}
		if a.id == "claude" && mismatchedLabel(profile.Label, profile.Email) {
			acct.Warning = "Label differs from saved login. Use Add account for a different login."
		}
		view.Accounts = append(view.Accounts, acct)
	}
	return view, true
}

func (v Provider) switchTo(home, id string) error {
	for _, account := range v.Accounts {
		if account.ID != id {
			continue
		}
		if v.Active == id {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "omarchy-agent-account-use", v.ID, id)
		cmd.Dir = home
		if !filepath.IsAbs(cmd.Path) || cmd.Run() != nil {
			return errors.New("Omarchy could not confirm the switch, check omarchy agent account list before retrying")
		}
		return nil
	}
	return errors.New("unknown Omarchy account")
}

// rename asks Omarchy, which owns these accounts, and reports the ID the
// account answers to under its new name.
func (v Provider) rename(home, id, name string) (string, error) {
	if !slices.ContainsFunc(v.Accounts, func(a Account) bool { return a.ID == id }) {
		return "", errors.New("unknown Omarchy account")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "omarchy-agent-account-state", "rename", v.ID, id, name)
	cmd.Dir = home
	out, err := cmd.Output()
	var renamed struct {
		ID string `json:"id"`
	}
	if !filepath.IsAbs(cmd.Path) || err != nil || json.Unmarshal(out, &renamed) != nil || !validID.MatchString(renamed.ID) {
		return "", errors.New("Omarchy could not rename the account, check omarchy agent account list before retrying")
	}
	// Omarchy's panel takes account names from its usage record.
	if update, err := exec.LookPath("omarchy-agent-usage-update"); err == nil {
		refresh := exec.Command(update, "--limits-only", v.ID)
		refresh.Dir = home
		if refresh.Start() == nil {
			go func() { _ = refresh.Wait() }()
		}
	}
	return renamed.ID, nil
}

// Recheck under the same lock used to disable the policy. Only Omarchy
// moves sign-ins, and only its display records inform the decision.
func (s store) autoOmarchy(a agent) (Provider, error) {
	v, ok := s.omarchy(a)
	if !ok || v.choose() == v.Active {
		return v, nil
	}
	err := s.edit(a, func(r *registry) error {
		current, ok := s.omarchy(a)
		if !ok || !r.OmarchyAuto || current.Active != v.Active {
			return nil
		}
		next := current.choose()
		if next == current.Active {
			return nil
		}
		if err := current.switchTo(s.home, next); err != nil {
			return err
		}
		return nil
	})
	v, _ = s.omarchy(a)
	return v, err
}

// omarchySole names the one sign-in Omarchy holds for an agent, which Takt
// shows as its primary profile. Removing it goes through Omarchy, so its
// registry and its panel stay true.
func (s store) omarchySole(a agent) string {
	var reg omarchyRegistry
	if read(filepath.Join(s.state, "accounts", a.id+".json"), &reg) != nil || len(reg.Accounts) != 1 || !validID.MatchString(reg.Accounts[0].ID) {
		return ""
	}
	return reg.Accounts[0].ID
}
