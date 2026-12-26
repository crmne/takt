package accounts

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const claudeAnswer = `{"five_hour":{"utilization":41.5,"resets_at":"2099-01-01T05:00:00+00:00"},
"seven_day":{"utilization":13.0,"resets_at":"2099-01-04T05:00:00+00:00"},"seven_day_opus":null,
"limits":[{"kind":"weekly_all","percent":13,"scope":null},
{"kind":"weekly_scoped","percent":12,"resets_at":"2099-01-04T05:00:00+00:00","scope":{"model":{"id":null,"display_name":"Fable"}}}]}`

// signIn writes a Claude Code sign-in with a made-up token into home.
func signIn(t *testing.T, home string, expires time.Time) {
	t.Helper()
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	saveSignIn(t, home, "test-token", expires, time.Now().Add(24*time.Hour))
}

func saveSignIn(t *testing.T, home, token string, expires, renews time.Time) {
	t.Helper()
	body := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d,"refreshTokenExpiresAt":%d,"subscriptionType":"max","rateLimitTier":"default_claude_max_5x"}}`, token, expires.UnixMilli(), renews.UnixMilli())
	if err := os.WriteFile(filepath.Join(home, ".credentials.json"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

// anthropic stands in for the usage endpoint and counts what it is asked.
func anthropic(t *testing.T, status *int, asked *int) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/profile" {
			// No answer here: the plan in the sign-in file stands.
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		*asked++
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("asked without the profile's sign-in")
		}
		if *status != http.StatusOK {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(*status)
			return
		}
		fmt.Fprint(w, claudeAnswer)
	}))
	t.Cleanup(server.Close)
	useAnthropic(t, server.URL)
}

func useAnthropic(t *testing.T, url string) {
	t.Helper()
	usage, profile := claudeUsageURL, claudeProfileURL
	claudeUsageURL, claudeProfileURL = url+"/usage", url+"/profile"
	t.Cleanup(func() { claudeUsageURL, claudeProfileURL = usage, profile })
}

// The sign-in file keeps naming the plan it was written with.
func TestClaudeNamesThePlanAnthropicNames(t *testing.T) {
	s := sandbox(t)
	profile, asked := `{"organization":{"organization_type":"claude_max","rate_limit_tier":"default_claude_max_20x"}}`, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/profile" {
			fmt.Fprint(w, claudeAnswer)
			return
		}
		asked++
		if profile == "" {
			w.WriteHeader(http.StatusTooManyRequests)
		}
		fmt.Fprint(w, profile)
	}))
	t.Cleanup(server.Close)
	useAnthropic(t, server.URL)
	signIn(t, filepath.Join(s.home, ".claude"), time.Now().Add(time.Hour))
	a, _ := lookup("claude")
	see := func(want string, asks int, after time.Duration) {
		t.Helper()
		c := s.cached(a, "primary")
		c.Checked = stamp(instant(c.Checked).Add(-after))
		c.PlanChecked = stamp(instant(c.PlanChecked).Add(-after))
		if err := write(s.cachePath(a, "primary"), c); err != nil && after > 0 {
			t.Fatal(err)
		}
		if got := list(t, "claude", false).Accounts[0]; got.Plan != want || got.Stale || asked != asks {
			t.Fatalf("plan %q after asking %d times, want %q after %d", got.Plan, asked, want, asks)
		}
	}
	see("Ultra", 1, 0)
	profile = `{"organization":{"organization_type":"claude_pro","rate_limit_tier":"default_claude_ai"}}`
	see("Ultra", 1, 2*time.Minute)
	see("Pro", 2, 4*time.Minute)
	profile = ""
	see("Pro", 3, 6*time.Minute)
}

func TestClaudeAsksForASignInItCannotUse(t *testing.T) {
	s := sandbox(t)
	home := filepath.Join(s.home, ".claude")
	onRefusal := func() {}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			onRefusal()
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/profile" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, claudeAnswer)
	}))
	t.Cleanup(server.Close)
	useAnthropic(t, server.URL)
	soon, later, past := time.Now().Add(time.Hour), time.Now().Add(24*time.Hour), time.Now().Add(-time.Hour)
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	see := func(why string, want bool) {
		t.Helper()
		if got := list(t, "claude", true).Accounts[0]; got.Reauth != want || got.Reauth != (got.Warning == signInAgain) {
			t.Fatalf("%s: %+v", why, got)
		}
	}
	saveSignIn(t, home, "good", soon, later)
	see("a working sign-in", false)
	saveSignIn(t, home, "bad", soon, later)
	see("turned away", true)
	saveSignIn(t, home, "good", soon, later)
	see("signed in again", false)
	saveSignIn(t, home, "good", past, later)
	see("Claude Code can still renew it", false)
	saveSignIn(t, home, "good", past, past)
	see("nothing left to renew it with", true)
	saveSignIn(t, home, "bad", soon, later)
	onRefusal = func() { saveSignIn(t, home, "good", soon, later) }
	see("Claude Code renewed it meanwhile", false)
}

func TestClaudeAsksAnthropicItself(t *testing.T) {
	s := sandbox(t)
	status, asked := http.StatusOK, 0
	anthropic(t, &status, &asked)
	signIn(t, filepath.Join(s.home, ".claude"), time.Now().Add(time.Hour))
	a := list(t, "claude", false).Accounts[0]
	if a.Stale || a.Plan != "Max 5x" || len(a.Windows) != 3 || a.Windows[0] != (Window{"Session (5-hour)", 41.5, "2099-01-01T05:00:00Z"}) ||
		a.Windows[1].Name != "Weekly (7-day)" || a.Windows[2].Name != "Fable Weekly" || a.Windows[2].Used != 12 {
		t.Fatalf("%+v", a)
	}
	// A second look inside the minute reads the saved answer.
	if list(t, "claude", false); asked != 1 {
		t.Fatal("asked Anthropic", asked, "times within a minute")
	}
	b, _ := os.ReadFile(s.cachePath(agents[0], "primary"))
	if strings.Contains(string(b), "test-token") {
		t.Fatal("saved the sign-in with the reading")
	}
}

func TestClaudeWaitsWhenAnthropicRefuses(t *testing.T) {
	s := sandbox(t)
	status, asked := http.StatusOK, 0
	anthropic(t, &status, &asked)
	signIn(t, filepath.Join(s.home, ".claude"), time.Now().Add(time.Hour))
	list(t, "claude", false)
	status = http.StatusTooManyRequests
	// The refusal keeps the reading, and its wait outlasts an asked-for refresh.
	if a := list(t, "claude", true).Accounts[0]; a.Stale || len(a.Windows) != 3 || a.Warning != "" {
		t.Fatalf("a refusal replaced the reading: %+v", a)
	}
	if list(t, "claude", true); asked != 2 {
		t.Fatal("asked again before the wait Anthropic named:", asked)
	}
}

func TestClaudeKeepsStatusLineReadingWithoutASignIn(t *testing.T) {
	s := sandbox(t)
	status, asked := http.StatusOK, 0
	anthropic(t, &status, &asked)
	if _, err := Record("claude", "primary", []byte(`{"rate_limits":{"five_hour":{"used_percentage":20,"resets_at":4070908800}}}`)); err != nil {
		t.Fatal(err)
	}
	// No sign-in on disk (a Mac keeps it in the keychain), then an expired one.
	for range 2 {
		if a := list(t, "claude", true).Accounts[0]; a.Stale || len(a.Windows) != 1 || a.Windows[0].Used != 20 {
			t.Fatalf("%+v", a)
		}
		signIn(t, filepath.Join(s.home, ".claude"), time.Now().Add(-time.Hour))
	}
	if asked != 0 {
		t.Fatal("asked Anthropic without a current sign-in")
	}
}

func TestClaudeAsksForEachOmarchySignIn(t *testing.T) {
	s := sandbox(t)
	status, asked := http.StatusOK, 0
	anthropic(t, &status, &asked)
	for _, d := range []string{"accounts", "usage"} {
		if err := os.MkdirAll(filepath.Join(s.state, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(s.state, "accounts", "claude", "work")
	signIn(t, filepath.Join(s.home, ".claude"), time.Now().Add(time.Hour))
	signIn(t, other, time.Now().Add(time.Hour))
	registry := fmt.Sprintf(`{"active":"main","seated":"main","accounts":[{"id":"main","label":"Main","primary":true},{"id":"work","label":"Work","home":%q}]}`, other)
	if err := os.WriteFile(filepath.Join(s.state, "accounts", "claude.json"), []byte(registry), 0600); err != nil {
		t.Fatal(err)
	}
	// Omarchy's record is an hour old; Takt's own answer is the newer one.
	old := fmt.Sprintf(`{"accounts":[{"id":"main","fetchedAt":%d,"limits":[{"title":"Session","percent":0.9}]}]}`, time.Now().Add(-time.Hour).UnixMilli())
	if err := os.WriteFile(filepath.Join(s.state, "usage", "claude.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	p := list(t, "claude", false)
	if asked != 2 || len(p.Accounts) != 2 {
		t.Fatal(asked, p)
	}
	for _, a := range p.Accounts {
		if a.Stale || len(a.Windows) != 3 || a.Windows[0].Used != 41.5 {
			t.Fatalf("%+v", a)
		}
	}
	// While Anthropic refuses, a newer Omarchy record is the one shown.
	status = http.StatusTooManyRequests
	fresh := fmt.Sprintf(`{"accounts":[{"id":"main","fetchedAt":%d,"limits":[{"title":"Session","percent":0.5}]}]}`, time.Now().Add(time.Second).UnixMilli())
	if err := os.WriteFile(filepath.Join(s.state, "usage", "claude.json"), []byte(fresh), 0600); err != nil {
		t.Fatal(err)
	}
	if a := list(t, "claude", true).Accounts[0]; len(a.Windows) != 1 || a.Windows[0].Used != 50 {
		t.Fatalf("%+v", a)
	}
}
