package hook

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"takt.now/takt/internal/agentcli"
)

type herdrEvent struct {
	Cwd, SessionID, ConversationID, RootConversationID, AgentID, ParentAgentID string
	HookEventName                                                              string
	InvocationNum                                                              int
	Session                                                                    string   `json:"session_id"`
	Conversation                                                               string   `json:"conversation_id"`
	Roots                                                                      []string `json:"workspace_roots"`
}

// antigravity is the conversation the event says the terminal has open, or
// "". SessionStart runs for a new conversation only, so one reopened by ID
// or from the list is first known from PreInvocation, which runs before each
// model call: the first of a turn is enough. Helper agents run it too, with
// the conversation they work for as the root. Before 1.5.22 no event named
// the root, so there a PreInvocation may be a helper's.
func (e herdrEvent) antigravity() string {
	if e.RootConversationID != "" && e.RootConversationID != e.ConversationID {
		return ""
	}
	if e.HookEventName == "PreInvocation" && (e.RootConversationID == "" || e.InvocationNum > 0) {
		return ""
	}
	return e.ConversationID
}

// HerdrEvent handles providers with a recovery-only hook. Ignore messages,
// nested conversations and events that do not belong to an agent terminal.
func HerdrEvent(r io.Reader, getenv func(string) string, agent string, pid int) {
	if getenv("TAKT_JOB_ID") != "" || getenv("HC_TERMINAL_ID") == "" {
		return
	}
	var event herdrEvent
	if json.NewDecoder(io.LimitReader(r, 4<<20)).Decode(&event) != nil || event.AgentID != "" || event.ParentAgentID != "" {
		return
	}
	id := event.SessionID
	switch agent {
	case "Antigravity":
		if id = event.antigravity(); id == "" {
			return
		}
	case "Cursor":
		id = event.Session
		if id == "" {
			id = event.Conversation
		}
		if event.Cwd == "" && len(event.Roots) == 1 {
			event.Cwd = event.Roots[0]
		}
	case "Copilot", "OpenCode", "Amp":
	default:
		return
	}
	herdrResume(getenv, agent, pid, input{HookEventName: "SessionStart", SessionID: id, Cwd: event.Cwd})
}

// HerdrLaunch reports the conversation that argv is about to reopen, from
// the process that becomes the agent. An agent may run no hook until the next
// message, and a restart before that would lose the conversation.
func HerdrLaunch(getenv func(string) string, argv []string, pid int) {
	agent, id := resumedConversation(argv)
	if id == "" || getenv("TAKT_JOB_ID") != "" {
		return
	}
	cwd, err := os.Getwd()
	if err != nil {
		return
	}
	herdrResume(getenv, agent, pid, input{HookEventName: "SessionStart", SessionID: id, Cwd: cwd})
}

// resumedConversation is the agent and conversation of a command that only
// reopens a conversation by its ID.
func resumedConversation(argv []string) (agent, id string) {
	if len(argv) < 2 {
		return "", ""
	}
	a, ok := agentcli.Command(filepath.Base(argv[0]))
	if !ok || !a.IsResume(argv[1:]) {
		return "", ""
	}
	return a.Name, argv[len(argv)-1]
}

// A kept Herdr terminal needs an authenticated OSC 7577 report from the
// long-lived agent. Its icon and working directory don't identify a conversation.
// Never replay a prompt, shell command, or permission override from the event.
func herdrResume(getenv func(string) string, agent string, pid int, in input) {
	if runtime.GOOS != "linux" || getenv("HC_TERMINAL_ID") == "" || getenv("TAKT_AGENTS") == "off" || getenv("TAKT_HERDR_RESUME") == "off" {
		return
	}
	token := getenv("OSC7577_TOKEN")
	if token == "" || in.HookEventName != "SessionStart" {
		return
	}
	if parent := getenv("CODEX_THREAD_ID"); parent != "" && parent != in.SessionID {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	report := resumeReport(exe, agent, pid, in.SessionID, in.Cwd, token, time.Now().Unix(), getenv("TAKT_HERDR_PROFILE"), getenv("TAKT_HERDR_ORIGIN"))
	if report == "" {
		return
	}
	// stdout is the hook JSON channel. Only write to the controlling terminal.
	tty, err := resumeTTY(pid)
	if err != nil {
		return
	}
	defer tty.Close()
	_, _ = tty.WriteString(report)
}

var accountID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`)

func resumeReport(exe, agent string, pid int, id, cwd, token string, now int64, profile, origin string) string {
	if pid <= 1 || !strings.HasPrefix(cwd, "/") || strings.ContainsRune(cwd, 0) || token == "" {
		return ""
	}
	argv := []string{exe, "agent"}
	if profile != "" {
		if !accountID.MatchString(profile) {
			return ""
		}
		argv = append(argv, "--account", profile)
	} else if origin != "" {
		if !accountID.MatchString(origin) {
			return ""
		}
		argv = append(argv, "--resume-account", origin)
	}
	argv = append(argv, "--")
	i := slices.IndexFunc(agentcli.All, func(a agentcli.Agent) bool { return a.Name == agent })
	if i < 0 {
		return ""
	}
	a := agentcli.All[i]
	args := a.Resume(id)
	if len(args) == 0 {
		return ""
	}
	argv = append(argv, a.Commands[0])
	if a.ID == "codex" {
		argv = append(argv, "--no-daemon")
	}
	argv = append(argv, args...)
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	for i, s := range argv {
		argv[i] = enc(s)
	}
	body := fmt.Sprintf("pid=%d:time=%d:argv=%s:cwd=%s", pid, now, strings.Join(argv, ","), enc(cwd))
	mac := sha256.Sum256([]byte(body + ":" + token))
	return fmt.Sprintf("\033]7577;%s:mac=%x\033\\", body, mac)
}
