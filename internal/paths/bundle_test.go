package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A Mac's Homebrew links its bin/takt to the program in takt.app. What
// Takt copies elsewhere or serves is the bare one beside the bundle.
func TestStandalone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew links")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(rel string) string {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	bundled := put("keg/libexec/" + AppProgram)
	link := filepath.Join(root, "takt")
	if err := os.Symlink(bundled, link); err != nil {
		t.Fatal(err)
	}
	if got := Standalone(link); got != link {
		t.Errorf("with no bare program: %s", got)
	}
	bare := put("keg/libexec/takt")
	for _, exe := range []string{link, bundled} {
		if got := Standalone(exe); got != bare {
			t.Errorf("Standalone(%s) = %s, want %s", exe, got, bare)
		}
	}
	for _, exe := range []string{bare, put("bin/takt"), filepath.Join(root, "missing")} {
		if got := Standalone(exe); got != exe {
			t.Errorf("Standalone(%s) = %s", exe, got)
		}
	}
}

// The identifier is what macOS files people's privacy choices under: a
// release that changed it would ask everyone again.
func TestAppBundle(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(p)))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	plist := read("packaging/macos/Info.plist.in")
	for key, want := range map[string]string{"CFBundleIdentifier": "now.takt.takt", "CFBundleExecutable": filepath.Base(AppProgram)} {
		if !strings.Contains(plist, "<key>"+key+"</key>\n  <string>"+want+"</string>") {
			t.Errorf("%s isn't %s", key, want)
		}
	}
	if !strings.Contains(read("packaging/homebrew/takt.rb.in"), `bin.install_symlink libexec/"`+AppProgram+`"`) {
		t.Error("the Homebrew formula doesn't link the bundle's program")
	}
}
