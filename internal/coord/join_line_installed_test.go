package coord

import (
	"strings"
	"testing"
)

// instFlag is the value of flag in a printed join line.
func instFlag(line, flag string) string {
	_, rest, ok := strings.Cut(line, " "+flag+" ")
	if !ok {
		return ""
	}
	value, _, _ := strings.Cut(rest, " ")
	return value
}

// The line for a machine with takt installed already names the same
// address, pin and token as the installer line, as takt worker join's
// flags, and carries every address the coordinator answers at in --urls:
// the one the line names first, each other one once, as the installer's
// own line does. Without it the worker retries one address only.
func TestInstalledJoinLine(t *testing.T) {
	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	port := serveLink(t, c)
	t.Setenv("TAKT_LINK_HOSTS", "workstation.local,192.168.1.20,workstation.local")

	lines, tok, err := c.joinLine(JoinOptions{})
	if err != nil {
		t.Fatal(err)
	}
	base := "https://workstation.local:" + port
	list := base + ",https://192.168.1.20:" + port
	if got := instFlag(lines.Installed, "--urls"); got != "'"+list+"'" {
		t.Fatalf("--urls %s\nwant    '%s'", got, list)
	}
	// The list is linkURLs', and it holds each address once.
	if got := strings.Join(c.linkURLs("workstation.local:"+port), ","); got != list {
		t.Fatalf("linkURLs %q, want %q", got, list)
	}
	tail := "--pin '" + c.linkPin + "' --token " + tok
	if !strings.Contains(lines.Installed, "--url '"+base+"' ") || !strings.HasSuffix(lines.Installed, tail) {
		t.Fatalf("line %q, want --url '%s' and ...%s", lines.Installed, base, tail)
	}
	// One token joins the machine, in both lines.
	if !strings.HasSuffix(lines.Sh, "--token "+tok) {
		t.Fatalf("the installer line carries another token than the installed one: %q %q", lines.Sh, lines.Installed)
	}
}

// As root the same join reads the token from a file, which keeps it out of
// sudo's log and the process list, and installs no coding agents: those
// belong to the person, whose own shell teaches them after the join.
func TestInstalledRootJoinLine(t *testing.T) {
	urls := []string{"https://coord.lan:7743", "https://192.168.1.20:7743"}
	got := installedRootJoinLine("sha256//abc=", urls)
	want := "sudo takt worker join --url 'https://coord.lan:7743' --urls 'https://coord.lan:7743,https://192.168.1.20:7743' --pin 'sha256//abc=' --token-file FILE --no-agents"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
