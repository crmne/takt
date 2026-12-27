package install

import (
	"strings"
	"testing"
)

// takt uninstall leaves the program a package manager installed, and
// says which command removes it.
func TestRemoveCommand(t *testing.T) {
	// Paths as they are, never this machine's links (a whole-machine
	// install links /usr/local/bin/takt into /usr/local/lib/takt).
	defer func(f func(string) (string, error)) { resolveLinks = f }(resolveLinks)
	resolveLinks = func(p string) (string, error) { return p, nil }
	for _, c := range []struct{ path, owner, want string }{
		{"/usr/bin/takt", "dpkg", "sudo apt remove takt"},
		{"/usr/bin/takt", "rpm", "sudo dnf remove takt"},
		{"/usr/bin/takt", "zypper", "sudo zypper remove takt"},
		{"/usr/bin/takt", "pacman", "sudo pacman -R takt"},
		{"/opt/homebrew/Cellar/takt/0.1.0/bin/takt", "", "brew uninstall takt"},
		{"/opt/homebrew/Cellar/takt/0.1.0/libexec/takt.app/Contents/MacOS/takt", "", "brew uninstall takt"},
		{"/usr/local/bin/takt", "", "sudo rm /usr/local/bin/takt"},
		{"/opt/takt/takt", "", ""},
	} {
		owner := func(string) string { return c.owner }
		if got := RemoveCommand(c.path, owner); got != c.want {
			t.Errorf("%s (%s): %q, want %q", c.path, c.owner, got, c.want)
		}
	}
	if got := StaysNote("/nowhere/takt"); !strings.HasSuffix(got, "remove takt the way it was installed") {
		t.Errorf("%q", got)
	}
}
