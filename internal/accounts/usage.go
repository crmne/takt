package accounts

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"takt.now/takt/internal/filelock"
)

// A reading older than freshness is shown as old and never decides an
// automatic switch. probeEvery is how often Takt asks a provider it can ask,
// so a reading it keeps up is always well inside freshness.
const (
	freshness  = 5 * time.Minute
	probeEvery = time.Minute
)

// Only short display fields can reach a remote client. Values elsewhere in
// provider output, including authentication errors, stay out of both cache
// and UI. Never treat missing limits as an unused account.
var label = regexp.MustCompile(`^[\pL\pN ._+()/-]{1,48}$`)

func display(v string) string {
	if label.MatchString(v) {
		return v
	}
	return ""
}

func stamp(t time.Time) string {
	if t.IsZero() || t.Year() > 9999 || t.Year() < 1970 {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func unix(seconds int64) string {
	if seconds <= 0 {
		return ""
	}
	return stamp(time.Unix(seconds, 0))
}

func instant(value string) time.Time {
	t, _ := time.Parse(time.RFC3339, value)
	return t
}

func (u *Usage) clean() bool {
	if u.Credits != nil && (*u.Credits < 0 || math.IsNaN(*u.Credits) || math.IsInf(*u.Credits, 0)) {
		return false
	}
	if (len(u.Windows) == 0 && u.Credits == nil) || len(u.Windows) > 32 {
		return false
	}
	u.Plan = display(u.Plan)
	for i, w := range u.Windows {
		if display(w.Name) == "" || w.Used < 0 || w.Used > 100 {
			return false
		}
		if w.Reset != "" {
			u.Windows[i].Reset = stamp(instant(w.Reset))
			if u.Windows[i].Reset == "" {
				return false
			}
		}
	}
	return true
}

func (u Usage) fresh(now time.Time) bool {
	age := now.Sub(instant(u.Updated))
	if age < 0 || age >= freshness || (len(u.Windows) == 0 && u.Credits == nil) {
		return false
	}
	for _, w := range u.Windows {
		if w.Reset != "" && !instant(w.Reset).After(now) {
			return false
		}
	}
	return true
}

type cache struct {
	expired bool
	Usage
	Checked string `json:"checked"`
	Failed  bool   `json:"failed,omitempty"`
	// Retry: the provider refused a check and asked Takt to wait until then.
	Retry string `json:"retry,omitempty"`
	// Refused: the last check was turned away for its sign-in.
	Refused bool `json:"refused,omitempty"`
	// PlanChecked: when the provider last named the plan itself.
	PlanChecked string `json:"plan_checked,omitempty"`
}

// SavedLimits warns that the last check failed. A surface that prints the
// reading's age beside it says the same thing, and shows the age alone.
const SavedLimits = "Latest usage unavailable. Showing saved limits."

const signInAgain = "Sign in to update limits."

// Thousands writes a whole number with separators: 12,345.
func Thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// due says whether the provider may be asked again at now.
func (c cache) due(now time.Time, force bool) bool {
	if now.Before(instant(c.Retry)) {
		return false
	}
	age := now.Sub(instant(c.Checked))
	return force || age < 0 || age >= probeEvery
}

// checked records a probe's answer in the cache at now.
func (c *cache) checked(v Usage, err error, now time.Time) {
	c.Checked = stamp(now)
	c.Retry = ""
	var wait limited
	if errors.As(err, &wait) {
		// The saved reading stands; it turns old by its own age.
		if wait.after > 0 {
			c.Retry = stamp(now.Add(wait.after))
		}
		return
	}
	if c.Refused = errors.Is(err, refused); c.Refused {
		// The next sign-in can be on another plan.
		c.PlanChecked = ""
	}
	c.Failed = err != nil || !v.clean()
	if !c.Failed {
		c.expired = false
		v.Updated = c.Checked
		c.Usage = v
	}
}

func (s store) cachePath(a agent, id string) string {
	return filepath.Join(s.dir(a), "usage-"+id+".json")
}

func (s store) cached(a agent, id string) cache {
	var c cache
	if read(s.cachePath(a, id), &c) != nil {
		return cache{}
	}
	if !c.clean() {
		c.Usage = Usage{}
	}
	c.Updated = stamp(instant(c.Updated))
	c.Checked = stamp(instant(c.Checked))
	return c
}

// Each refresh is bounded independently of a provider's response. Launches
// never wait for another process' probe. Refresh and switch use different
// locks so selecting an account doesn't wait for a slow network.
func (s store) collect(ctx context.Context, a agent, p profile, force bool) Account {
	c := s.cached(a, p.ID)
	now := time.Now()
	if p.ID == "primary" {
		if x, ok := s.omarchyUsage(a); ok {
			if instant(x.Updated).After(instant(c.Updated)) && !(a.id == "codex" && c.Credits != nil && c.fresh(now)) {
				// Being turned away since that reading was taken still counts.
				if c.Refused && !instant(x.Updated).After(instant(c.Checked)) {
					x.Refused, x.Failed = true, true
				}
				if c.PlanChecked != "" {
					x.Plan, x.PlanChecked = c.Plan, c.PlanChecked
				}
				if a.id == "codex" {
					x.Checked = c.Checked
				}
				c = x
			}
			if x.expired && (!c.fresh(now) || c.Failed) {
				c.expired = true
				c.Failed = true
			}
		}
	}
	canProbe := a.id == "grok" || a.id == "codex" || a.id == "agy" || a.id == "claude"
	if canProbe && c.due(now, force) {
		path := s.cachePath(a, p.ID)
		if os.MkdirAll(s.dir(a), 0700) == nil {
			if unlock, ok := filelock.TryLock(path + ".lock"); ok {
				defer unlock()
				if newer := s.cached(a, p.ID); instant(newer.Checked).After(instant(c.Checked)) {
					c = newer
				}
				if c.due(time.Now(), force) {
					v, err := s.probe(ctx, a, p)
					if err == nil && a.id == "claude" {
						c.nameClaudePlan(ctx, s.homeFor(a, p), &v, force)
					}
					now = time.Now()
					c.checked(v, err, now)
					// A renewal can outlast ctx, and its outcome still counts.
					if ctx.Err() == nil || err == nil || c.Refused {
						_ = s.saveUsage(a, p, c)
					}
				}
			}
		}
	}
	acct := c.account(p.ID, p.name(), now)
	acct.Reauth = (c.expired || c.Refused) && c.Failed && p.Bin == ""
	acct.SignedIn = acct.Plan != "" || s.signedIn(a, p)
	if len(acct.Windows) == 0 && acct.Credits == nil {
		switch a.id {
		case "grok":
			acct.Warning = "Open Grok and run /usage to check limits."
		case "claude":
			acct.Warning = "Start Claude Code to renew its sign-in."
		case "codex":
			acct.Warning = "Usage unavailable. Check Codex sign-in and app-server."
		case "agy":
			acct.Warning = "Usage unavailable. Check agy login and agy usage --json."
		default:
			acct.Warning = "This agent does not report its limits."
		}
	}
	if acct.Reauth {
		acct.Warning = signInAgain
	}
	return acct
}

func (c cache) account(id, name string, now time.Time) Account {
	if c.Windows == nil {
		c.Windows = []Window{}
	}
	acct := Account{ID: id, Name: name, Usage: c.Usage, Stale: c.Failed || !c.fresh(now)}
	if acct.Stale {
		switch {
		case c.Failed:
			acct.Warning = SavedLimits
		case c.Updated == "":
			acct.Warning = "Last update time unknown."
		}
		for _, w := range c.Windows {
			if w.Reset != "" && !instant(w.Reset).After(now) {
				acct.Warning = "Reset passed. Waiting for new limits."
				break
			}
		}
	}
	if len(c.Windows) == 0 && c.Credits == nil {
		acct.Warning = "Waiting for usage."
	}
	return acct
}

// A provider may have been removed or replaced while its probe ran. Don't
// save a result for a different profile or replace newer status line data.
func (s store) saveUsage(a agent, p profile, c cache) error {
	dir := s.dir(a)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	unlock, err := filelock.Lock(filepath.Join(dir, ".lock"))
	if err != nil {
		return err
	}
	defer unlock()
	r, err := s.load(a)
	if err != nil {
		return err
	}
	if !slices.Contains(r.Profiles, p) {
		return errors.New("profile changed during refresh")
	}
	if instant(s.cached(a, p.ID).Updated).After(instant(c.Checked)) {
		return nil
	}
	return write(s.cachePath(a, p.ID), c)
}

// choose uses only fresh, unambiguous exhaustion and never crosses providers.
// A model-specific cap alone does not mean the whole account is exhausted.
func (v Provider) choose() string {
	exhausted := false
	var identity string
	for _, a := range v.Accounts {
		if a.ID == v.Active && !a.Stale {
			for _, w := range a.Windows {
				if w.Used >= 100 && w.Reset != "" && general(w.Name) {
					exhausted = true
					identity = a.identity
				}
			}
		}
	}
	if !v.Auto || !exhausted {
		return v.Active
	}
	for _, a := range v.Accounts {
		if a.ID == v.Active || (identity != "" && identity == a.identity) || a.Stale || len(a.Windows) == 0 {
			continue
		}
		ready := false
		for _, w := range a.Windows {
			if w.Used >= 100 {
				ready = false
				break
			}
			if w.Reset != "" && general(w.Name) {
				ready = true
			}
		}
		if ready {
			return a.ID
		}
	}
	return v.Active
}

func general(name string) bool {
	switch name {
	case "Session", "Session (5-hour)", "Weekly", "Weekly (7-day)", "Daily", "Monthly", "Spend limit":
		return true
	}
	return false
}

func (s store) inspect(ctx context.Context, a agent, r registry, force bool) (Provider, error) {
	v := Provider{ID: a.id, Name: a.name, Active: r.Active, Auto: r.Auto, Switchable: len(r.Profiles) > 1, AutoSupported: len(r.Profiles) > 1,
		Impact: "New Takt launches only. Running sessions keep their profile.", Accounts: make([]Account, len(r.Profiles))}
	var group sync.WaitGroup
	// Do not start a fleet of CLI processes for a long list of profiles.
	slots := make(chan struct{}, 2)
	for i, p := range r.Profiles {
		group.Go(func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
				v.Accounts[i] = s.collect(ctx, a, p, force)
			case <-ctx.Done():
				v.Accounts[i] = s.cached(a, p.ID).account(p.ID, p.name(), time.Now())
			}
		})
	}
	group.Wait()
	if next := v.choose(); next != v.Active && ctx.Err() == nil {
		err := s.edit(a, func(current *registry) error {
			if current.Auto && current.Active == v.Active && slices.Equal(current.Profiles, r.Profiles) {
				current.Active = next
			}
			v.Active = current.Active
			return nil
		})
		if err != nil {
			return v, err
		}
	}
	return v, nil
}

func (s store) present(a agent) bool {
	for _, path := range []string{filepath.Join(s.dir(a), "profiles.json"), s.cachePath(a, "primary"), s.homeFor(a, profile{})} {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	if _, ok := s.omarchyUsage(a); ok {
		return true
	}
	bin := a.id
	if bin == "cursor" {
		bin = "agent"
	}
	_, err := exec.LookPath(bin)
	return err == nil
}

// List also runs the opt-in automatic switch policy while a panel is open.
// The common path reads a local cache without starting an agent or a job.
func List(ctx context.Context, refresh bool) (Snapshot, error) {
	s, err := open()
	if err != nil {
		return Snapshot{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	views := make([]Provider, len(agents))
	failures := make([]error, len(agents))
	var group sync.WaitGroup
	for i, a := range agents {
		group.Go(func() {
			if _, ok := s.omarchyProfiles(a); ok {
				s.refreshOmarchyClaude(ctx, a, refresh)
				views[i], failures[i] = s.autoOmarchy(a)
				return
			}
			if !s.present(a) {
				return
			}
			r, err := s.load(a)
			if err != nil {
				failures[i] = err
				return
			}
			views[i], failures[i] = s.inspect(ctx, a, r, refresh)
		})
	}
	group.Wait()
	snap := Snapshot{Providers: []Provider{}, Permissions: s.permissions()}
	for i, v := range views {
		if failures[i] != nil {
			return Snapshot{}, fmt.Errorf("%s: %w", agents[i].name, failures[i])
		}
		if v.ID != "" {
			if v.ID == "claude" {
				for j, a := range v.Accounts {
					if strings.EqualFold(a.Plan, "Max 20x") || strings.EqualFold(a.Plan, "Max 20×") {
						v.Accounts[j].Plan = "Ultra"
					}
				}
			}
			snap.Providers = append(snap.Providers, v)
		}
	}
	return snap, nil
}

func (s store) profile(a agent, id string) (profile, error) {
	r, err := s.load(a)
	if err != nil {
		return profile{}, err
	}
	if id == "" {
		id = s.profileID(a)
	}
	i := r.index(id)
	if i < 0 {
		return profile{}, errors.New("unregistered account profile")
	}
	return r.Profiles[i], nil
}

// Record accepts a normalized sample from a local adapter, or Claude Code's
// official statusLine event. Only the meter fields are persisted.
func Record(providerID, id string, b []byte) (Usage, error) {
	a, err := provider(providerID)
	if err != nil {
		return Usage{}, err
	}
	s, err := open()
	if err != nil {
		return Usage{}, err
	}
	p, err := s.profile(a, id)
	if err != nil {
		return Usage{}, err
	}
	u, err := decodeSample(a, b)
	if err != nil {
		return Usage{}, err
	}
	if len(u.Windows) == 0 && u.Credits == nil && a.id == "claude" {
		return Usage{}, nil
	}
	if !u.clean() {
		return Usage{}, errors.New("invalid usage sample")
	}
	u.Updated = stamp(time.Now())
	return u, s.saveUsage(a, p, cache{Usage: u, Checked: u.Updated})
}

func (u Usage) String() string {
	var meters []string
	if u.Credits != nil {
		meters = append(meters, Thousands(int64(*u.Credits))+" credits left")
	}
	for _, w := range u.Windows {
		line := fmt.Sprintf("%s %.0f%%", w.Name, w.Used)
		if w.Reset != "" {
			line += " (resets " + w.Reset + ")"
		}
		meters = append(meters, line)
	}
	return strings.Join(meters, "  ")
}
