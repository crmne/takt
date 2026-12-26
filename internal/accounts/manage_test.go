package accounts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestOmarchySwitchPolicy(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("Omarchy shell helpers")
	}
	s := sandbox(t)
	for _, dir := range []string{"accounts", "usage"} {
		if err := os.MkdirAll(filepath.Join(s.state, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(s.home, "omarchy-agent-account-use"), "#!/bin/sh\necho \"$*\" >> \"$HOME/result\"\n")
	reg := func(second string) {
		write(filepath.Join(s.state, "accounts", "claude.json"), fmt.Sprintf(`{"active":"main","accounts":[{"id":"main","accountId":"first"},{"id":"work","accountId":%q}]}`, second))
	}
	reset := stamp(time.Now().Add(time.Hour))
	now := time.Now().UnixMilli()
	write(filepath.Join(s.state, "usage", "claude.json"), fmt.Sprintf(`{"accounts":[{"id":"main","fetchedAt":%d,"limits":[{"label":"Weekly (7-day)","percent":1,"resetsAt":%q}]},{"id":"work","fetchedAt":%d,"limits":[{"label":"Weekly (7-day)","percent":0,"resetsAt":%q}]}]}`, now, reset, now, reset))
	reg("first")
	if list(t, "claude", false).Auto {
		t.Fatal("enabled by default")
	}
	change(t, "auto", "claude", "on")
	v := list(t, "claude", false)
	if !v.Auto || v.choose() != "main" || v.Accounts[1].Warning == "" {
		t.Fatal("duplicate profile eligible")
	}
	reg("second")
	list(t, "claude", false)
	change(t, "auto", "claude", "off")
	list(t, "claude", false)
	if got, _ := os.ReadFile(filepath.Join(s.home, "result")); string(got) != "claude work\n" {
		t.Fatal("expected exactly one switch")
	}
}

func TestManageOmarchyConfirmation(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("Omarchy shell helpers")
	}
	s := sandbox(t)
	root := filepath.Join(s.state, "accounts")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "claude.json"), []byte(`{"active":"main","accounts":[{"id":"main","primary":true},{"id":"work"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"add", "remove"} {
		if err := os.WriteFile(filepath.Join(s.home, "omarchy-agent-account-"+name), []byte("#!/bin/sh\necho \""+name+" $*\" >> \"$HOME/result\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	old := os.Stdin
	t.Cleanup(func() { os.Stdin = old })
	run := func(id, answer string) error {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		os.Stdin = r
		if _, err := w.WriteString(answer + "\n"); err != nil {
			t.Fatal(err)
		}
		w.Close()
		return Manage("remove", "claude", id)
	}
	if err := Manage("add", "claude", ""); err != nil {
		t.Fatal(err)
	}
	if run("work", "other") == nil || run("missing", "missing") == nil {
		t.Fatal("unconfirmed deletion")
	}
	// The selected profile can go too: Omarchy hands its sessions on.
	for _, id := range []string{"work", "main"} {
		if err := run(id, id); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(s.home, "result")); string(b) != "add claude\nremove --yes --agent claude work\nremove --yes --agent claude main\n" {
		t.Fatalf("wrong helper arguments: %q", b)
	}
}

// Any profile can be removed. A selected added profile hands over to the
// primary one first, and removing the primary signs the agent out.
func TestRemoveTheSelectedAndTheLastProfile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in agent is a shell script")
	}
	s := sandbox(t)
	if err := os.WriteFile(filepath.Join(s.home, "grok"), []byte("#!/bin/sh\necho \"grok $*\" >> \"$HOME/result\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	add(t, "grok", "work")
	change(t, "use", "grok", "work")
	old := os.Stdin
	t.Cleanup(func() { os.Stdin = old })
	remove := func(id string) error {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		os.Stdin = r
		w.WriteString(id + "\n")
		w.Close()
		return Manage("remove", "grok", id)
	}
	if err := remove("work"); err != nil {
		t.Fatal(err)
	}
	if p := list(t, "grok", false); p.Active != "primary" || len(p.Accounts) != 1 {
		t.Fatalf("%+v", p)
	}
	if err := os.WriteFile(s.cachePath(agents[6], "primary"), []byte(`{}`), 0600); err != nil || agents[6].id != "grok" {
		t.Fatal(err, agents[6].id)
	}
	if err := remove("primary"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(s.home, "result")); !strings.HasSuffix(string(b), "grok logout\n") {
		t.Fatalf("did not sign out: %q", b)
	}
	if _, err := os.Stat(s.cachePath(agents[6], "primary")); !os.IsNotExist(err) {
		t.Fatal("kept the signed-out profile's reading")
	}
	// An agent with no sign-out command says where to do it.
	if err := Manage("remove", "pi", "primary"); err == nil || !strings.Contains(err.Error(), "sign out inside Pi") {
		t.Fatal(err)
	}
}

func TestStaleClaudeLabelKeepsIdentityPrivate(t *testing.T) {
	s := sandbox(t)
	dir := filepath.Join(s.state, "accounts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "claude.json"), []byte(`{"active":"main","accounts":[{"id":"main","label":"old@example.invalid","email":"actual@example.invalid","primary":true},{"id":"work","label":"Work"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	v := list(t, "claude", false)
	b, err := json.Marshal(v)
	if err != nil || strings.Contains(string(b), "@") || !strings.Contains(v.Accounts[0].Warning, "Add account") || v.Accounts[0].Reauth {
		t.Fatal("incorrect mismatch guidance or private data")
	}
}

func TestRename(t *testing.T) {
	sandbox(t)
	add(t, "codex", "Work")
	change(t, "use", "codex", "Work")
	if id, err := Rename("codex", "Work", "  Side   project (2) "); err != nil || id != "Work" {
		t.Fatal(id, err)
	}
	if id, err := Rename("codex", "primary", "Home"); err != nil || id != "primary" {
		t.Fatal(id, err)
	}
	v := list(t, "codex", false)
	if v.Active != "Work" || v.Accounts[0].ID != "primary" || v.Accounts[0].Name != "Home" || v.Accounts[1].ID != "Work" || v.Accounts[1].Name != "Side project (2)" {
		t.Fatal("a rename changes the name shown and nothing else", v)
	}
	if id := apply(t, []string{"codex"}); id != "Work" {
		t.Fatal("renamed profile no longer launches", id)
	}
	for _, name := range []string{"", "   ", "a;id", "$(id)", "me@example.invalid", strings.Repeat("x", 49), "home", "PRIMARY"} {
		if _, err := Rename("codex", "Work", name); err == nil {
			t.Fatal("accepted name", name)
		}
	}
	if _, err := Rename("codex", "nope", "Else"); err == nil {
		t.Fatal("renamed an unknown account")
	}
	// Its own ID is always free to take back, and leaves no label behind.
	if _, err := Rename("codex", "Work", "Work"); err != nil || list(t, "codex", false).Accounts[1].Name != "Work" {
		t.Fatal(err)
	}
}

func TestRenameOmarchyAccount(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("Omarchy shell helpers")
	}
	s := sandbox(t)
	if err := os.MkdirAll(filepath.Join(s.state, "accounts"), 0700); err != nil {
		t.Fatal(err)
	}
	reg := filepath.Join(s.state, "accounts", "claude.json")
	// A dot after the domain is the same address: no mismatch to warn about.
	if err := os.WriteFile(reg, []byte(`{"active":"main","accounts":[{"id":"main","label":"me@example.invalid.","email":"me@example.invalid","primary":true},{"id":"work","label":"Work"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if v := list(t, "claude", false); strings.Contains(v.Accounts[0].Warning, "Label") || v.Accounts[0].Name != "main" {
		t.Fatal(v.Accounts[0])
	}
	state := filepath.Join(s.home, "omarchy-agent-account-state")
	if err := os.WriteFile(state, []byte("#!/bin/sh\nprintf '%s|' \"$@\" >> \"$HOME/result\"\necho '{\"id\":\"side-project\",\"label\":\"Side project\"}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if id, err := Rename("claude", "work", "Side project"); err != nil || id != "side-project" {
		t.Fatal(id, err)
	}
	if got, _ := os.ReadFile(filepath.Join(s.home, "result")); string(got) != "rename|claude|work|Side project|" {
		t.Fatalf("%q", got)
	}
	if _, err := Rename("claude", "nope", "Else"); err == nil {
		t.Fatal("renamed an unknown Omarchy account")
	}
	if err := os.WriteFile(state, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Rename("claude", "work", "Else"); err == nil || strings.Contains(err.Error(), "exit") {
		t.Fatal(err)
	}
}

func TestSingleProfileExpiry(t *testing.T) {
	s := sandbox(t)
	dir := filepath.Join(s.state, "usage")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"grok", "cursor", "copilot", "opencode"} {
		for status, want := range map[string]bool{"Sign-in expired": true, "Waiting for auth": false, "Limits paused": false, "": false} {
			data := fmt.Sprintf(`{"fetchedAt":%d,"usageStatusText":%q,"limits":[{"label":"Weekly","percent":0}]}`, time.Now().UnixMilli(), status)
			if err := os.WriteFile(filepath.Join(dir, provider+".json"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			if list(t, provider, false).Accounts[0].Reauth != want {
				t.Fatalf("%s %q", provider, status)
			}
		}
	}
}

// Omarchy's panel asks for a sign-in on either status. So does Takt's, for the
// Codex accounts it only knows from Omarchy.
func TestOmarchyCodexAccountWaitingForASignIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Omarchy runs on Linux")
	}
	s := sandbox(t)
	for _, d := range []string{"accounts", "usage"} {
		if err := os.MkdirAll(filepath.Join(s.state, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(s.home, "omarchy-agent-account-add"): "#!/bin/sh\n",
		filepath.Join(s.state, "accounts", "codex.json"):   `{"active":"main","accounts":[{"id":"main","label":"Main","primary":true},{"id":"work","label":"Work","home":"/nowhere"}]}`,
		filepath.Join(s.state, "usage", "codex.json"):      fmt.Sprintf(`{"accounts":[{"id":"main","fetchedAt":%d,"limits":[{"title":"Weekly","percent":0.1}]},{"id":"work","usageStatusText":"Waiting for auth","limitsStale":true,"limits":[{"title":"Weekly","percent":0.2}]}]}`, time.Now().UnixMilli()),
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	v := list(t, "codex", false)
	if v.Accounts[0].Reauth || !v.Accounts[1].Reauth || v.Accounts[1].Warning != signInAgain {
		t.Fatalf("%+v", v.Accounts)
	}
}

// A sign-in is often driven from another computer, so nothing may open a
// browser on this one: the link is printed for the person to open there.
func TestSignInPrintsItsLinkInsteadOfOpeningABrowser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("BROWSER is a Unix convention")
	}
	sandbox(t)
	t.Setenv("DISPLAY", ":0")
	t.Setenv("WAYLAND_DISPLAY", "wayland-1")
	t.Setenv("BROWSER", "/usr/bin/firefox")
	out := filepath.Join(t.TempDir(), "out")
	// The stand-in provider opens its link the way xdg-open would.
	// It also tries a link that comes back to this computer, and Omarchy's
	// launcher, which its account helper calls whatever BROWSER says.
	script := `"$BROWSER" https://example.test/login?code=1 > "$OUT"; echo "display=$DISPLAY$WAYLAND_DISPLAY" >> "$OUT"
"$BROWSER" 'https://example.test/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A4000' >> "$OUT"
omarchy-launch-browser --private https://example.test/private >> "$OUT"`
	if err := interactive([]string{"/bin/sh", "-c", script}, "OUT="+out); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	if got := string(b); !strings.Contains(got, "  https://example.test/login?code=1\n") || !strings.Contains(got, "display=\n") ||
		strings.Contains(got, "localhost") || !strings.Contains(got, "paste the code") || !strings.Contains(got, "  https://example.test/private\n") {
		t.Fatalf("%q", got)
	}
}
