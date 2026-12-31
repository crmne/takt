package hook

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHerdrResume(t *testing.T) {
	const id = "00000000-1234-5678-abcd-000000000001"
	for agent, tail := range map[string]string{"Codex": "codex --no-daemon resume ", "Claude Code": "claude --resume "} {
		got := resumeReport("/bin/takt", agent, 42, id, "/a b", "test", 123, "", "")
		args := strings.Fields("/bin/takt agent -- " + tail + id)
		for i, a := range args {
			args[i] = base64.StdEncoding.EncodeToString([]byte(a))
		}
		body := "pid=42:time=123:argv=" + strings.Join(args, ",") + ":cwd=L2EgYg=="
		want := fmt.Sprintf("\033]7577;%s:mac=%x\033\\", body, sha256.Sum256([]byte(body+":test")))
		if got != want {
			t.Errorf("%s resume report mismatch", agent)
		}
	}
	for _, bad := range []string{"", "--last", id + ";sh", id + "\n"} {
		if resumeReport("/bin/takt", "Codex", 42, bad, "/a", "test", 123, "", "") != "" {
			t.Error("accepted invalid ID")
		}
	}
	if resumeReport("/bin/takt", "other", 42, id, "/a", "test", 123, "", "") != "" || resumeReport("/bin/takt", "Codex", 42, id, "/a", "", 123, "", "") != "" {
		t.Error("unexpected report")
	}
}

// Antigravity runs SessionStart for a new conversation only. One reopened
// from its list is known from the first model call of a turn.
func TestAntigravityConversation(t *testing.T) {
	const id, helper = "00000000-1234-5678-abcd-000000000001", "00000000-1234-5678-abcd-000000000002"
	for _, tc := range []struct{ event, want string }{
		{`{"hookEventName":"SessionStart","conversationId":"` + id + `","rootConversationId":"` + id + `"}`, id},
		{`{"hookEventName":"SessionStart","conversationId":"` + id + `"}`, id}, // before 1.5.22
		{`{"hookEventName":"PreInvocation","conversationId":"` + id + `","rootConversationId":"` + id + `","invocationNum":0}`, id},
		{`{"hookEventName":"PreInvocation","conversationId":"` + id + `","rootConversationId":"` + id + `"}`, id},
		{`{"hookEventName":"PreInvocation","conversationId":"` + id + `","rootConversationId":"` + id + `","invocationNum":3}`, ""},
		{`{"hookEventName":"PreInvocation","conversationId":"` + helper + `","rootConversationId":"` + id + `"}`, ""},
		{`{"hookEventName":"PreInvocation","conversationId":"` + helper + `"}`, ""}, // may be a helper agent's
	} {
		var e herdrEvent
		if err := json.Unmarshal([]byte(tc.event), &e); err != nil {
			t.Fatal(err)
		}
		if got := e.antigravity(); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.event, got, tc.want)
		}
	}
}

func TestResumedConversation(t *testing.T) {
	const id = "00000000-1234-5678-abcd-000000000001"
	for _, tc := range []struct{ argv, agent, id string }{
		{"agy --conversation " + id, "Antigravity", id},
		{"agy --no-server --dangerously-skip-permissions --conversation " + id, "Antigravity", id},
		{"/opt/bin/agy --conversation " + id, "Antigravity", id},
		{"codex resume " + id, "Codex", id},
		{"codex --yolo resume " + id, "Codex", id},
		{"codex --no-daemon --yolo resume " + id, "Codex", id},
		{"claude --resume " + id, "Claude Code", id},
		{"claude --dangerously-skip-permissions --resume " + id, "Claude Code", id},
		{"agy", "", ""},
		{"agy --conversation latest", "", ""},
		{"agy --conversation " + id + " --print hi", "", ""},
		{"vim --resume " + id, "", ""},
	} {
		if agent, got := resumedConversation(strings.Fields(tc.argv)); agent != tc.agent || got != tc.id {
			t.Errorf("%s: got %q %q", tc.argv, agent, got)
		}
	}
}

func TestResumeProfile(t *testing.T) {
	const id = "00000000-1234-5678-abcd-000000000001"
	report := resumeReport("/bin/takt", "Codex", 42, id, "/a", "test", 123, "Work", "Auto")
	if !strings.Contains(report, base64.StdEncoding.EncodeToString([]byte("--account"))+","+base64.StdEncoding.EncodeToString([]byte("Work"))) {
		t.Fatal("missing account pin")
	}
	if resumeReport("/bin/takt", "Codex", 42, id, "/a", "test", 123, "--invalid", "") != "" {
		t.Fatal("invalid account")
	}
}

func TestResumeAutomaticAccount(t *testing.T) {
	const id = "00000000-1234-5678-abcd-000000000001"
	report := resumeReport("/bin/takt", "Claude Code", 42, id, "/a", "test", 123, "", "Work")
	if !strings.Contains(report, base64.StdEncoding.EncodeToString([]byte("--resume-account"))+","+base64.StdEncoding.EncodeToString([]byte("Work"))) {
		t.Fatal("missing automatic account")
	}
	if resumeReport("/bin/takt", "Claude Code", 42, id, "/a", "test", 123, "", "--bad") != "" {
		t.Fatal("invalid automatic account")
	}
}

func TestScrubbedHerdrTokenFallback(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux recovery")
	}
	const id = "00000000-1234-5678-abcd-000000000001"
	if resumeReport("/bin/takt", "Codex", 42, id, "/a", strings.Repeat("*", 32), 123, "", "") != "" {
		t.Fatal("accepted scrubbed asterisk token")
	}
	rt := t.TempDir()
	pid := os.Getpid()
	baseEnv := map[string]string{
		"XDG_RUNTIME_DIR":    rt,
		"HC_TERMINAL_ID":     "t4c",
		"TAKT_AGENT_SESSION": "5TUVHH4D2MH455BD6BP6TGGEME",
		"OSC7577_TOKEN":      "0123456789abcdef0123456789abcdef",
	}
	getenv := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	// Stale token for a dead PID should be swept on save.
	tokDir := filepath.Join(rt, "takt", "herdr-tokens")
	if err := os.MkdirAll(tokDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(tokDir, "DEADSESSION")
	if err := os.WriteFile(stale, []byte("999999999\nt1\nabc\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	SaveHerdrToken(getenv(baseEnv), "codex", pid)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale dead-PID token was not swept")
	}

	// Simulate Codex 0.180+ scrubbing OSC7577_TOKEN to asterisks.
	scrubbed := map[string]string{
		"XDG_RUNTIME_DIR":    rt,
		"HC_TERMINAL_ID":     "t4c",
		"TAKT_AGENT_SESSION": "5TUVHH4D2MH455BD6BP6TGGEME",
		"OSC7577_TOKEN":      strings.Repeat("*", 32),
	}
	if got := loadHerdrToken(getenv(scrubbed), pid); got != baseEnv["OSC7577_TOKEN"] {
		t.Fatalf("got %q, want %q", got, baseEnv["OSC7577_TOKEN"])
	}
	// Mismatched PID or terminal ID must not load the token.
	if got := loadHerdrToken(getenv(scrubbed), pid+1); got != "" {
		t.Fatalf("loaded token for wrong PID: %q", got)
	}
	wrongTerm := map[string]string{
		"XDG_RUNTIME_DIR":    rt,
		"HC_TERMINAL_ID":     "t99",
		"TAKT_AGENT_SESSION": "5TUVHH4D2MH455BD6BP6TGGEME",
	}
	if got := loadHerdrToken(getenv(wrongTerm), pid); got != "" {
		t.Fatalf("loaded token for wrong terminal: %q", got)
	}
}
