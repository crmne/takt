package hook

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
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
		{"/opt/bin/agy --conversation " + id, "Antigravity", id},
		{"codex resume " + id, "Codex", id},
		{"claude --resume " + id, "Claude Code", id},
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
