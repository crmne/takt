package hook

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"
)

// hookWrappers are the programs another hook puts in front of a command to
// run it, such as rtk, which turns cargo test into rtk cargo test before
// Takt's hook sees it: TAKT_HOOK_WRAPPERS, and the names in the user's and
// the machine's hook-wrappers files.
func hookWrappers(getenv func(string) string) map[string]bool {
	names := getenv("TAKT_HOOK_WRAPPERS")
	for _, path := range wrapperFiles() {
		if b, err := os.ReadFile(path); err == nil {
			names += "\n" + string(b)
		}
	}
	return lookThrough(names)
}

// wrapperFiles are where the user's and the whole machine's lists are (the
// machine's not on Windows). A test binary reads neither.
var wrapperFiles = func() []string {
	if testing.Testing() {
		return nil
	}
	var out []string
	// ~/.config, as documented, and the platform's own (macOS's Application Support, XDG_CONFIG_HOME).
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".config", "takt", "hook-wrappers"))
	}
	if dir, err := os.UserConfigDir(); err == nil && (len(out) == 0 || filepath.Join(dir, "takt", "hook-wrappers") != out[0]) {
		out = append(out, filepath.Join(dir, "takt", "hook-wrappers"))
	}
	if runtime.GOOS != "windows" {
		out = append(out, "/etc/takt/hook-wrappers")
	}
	return out
}

// lookThrough is a list of names, separated by spaces, commas or lines, as
// a set, without those the hook already runs past itself (env, nice, npx).
func lookThrough(names string) map[string]bool {
	set := map[string]bool{}
	for _, n := range strings.FieldsFunc(names, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		if !builtinLauncher(n) {
			set[n] = true
		}
	}
	return set
}

// shimLine is a looked-through wrapper's line as typed, with a folder first
// on its PATH that holds a program named after the one the wrapper runs.
// That program runs it as a Takt job, with the arguments the wrapper
// gives it, so the wrapper still runs here, on the job's output: rtk's
// cargo filter reads the job's cargo output. It takes its folder off PATH
// first, so a job that takt run runs here finds the real program.
func shimLine(command string, f *Finding, project string) (string, bool) {
	exe, err := taktExe()
	if err != nil {
		return "", false
	}
	// The job's line as for the whole command (its features: xcodebuild
	// needs darwin), then the program the wrapper runs, with its arguments.
	job := takeLine(f, project, true, "command")
	run := strings.TrimSuffix(strings.TrimSpace(f.Run), "&")
	if !strings.HasSuffix(job, "-- "+run) {
		return "", false
	}
	job = strings.TrimSuffix(job, run) + shellWord(f.Shim)
	script := "#!/bin/sh\n" +
		"# Takt's hook: " + f.Shim + ", run by a wrapper on an agent's line, as a Takt job.\n" +
		// Anything may have put folders in front of it, so take it out wherever
		// it is, and keep the empty entries (the current folder) as they are.
		// A subshell does the work, so the line's own variables (--env) keep their values.
		// The trailing dot keeps a final newline that $(...) would drop.
		`PATH=$(d=${0%/*} p=:$PATH:; while case $p in (*:"$d":*) true ;; (*) false ;; esac; do p=${p%%:"$d":*}:${p#*:"$d":}; done; p=${p#:}; printf '%s.' "${p%:}")` + "\n" +
		`PATH=${PATH%.}` + "\n" +
		"exec " + shellWord(exe) + strings.TrimPrefix(job, "takt") + ` "$@"` + "\n"
	dir, err := writeShim(f.Shim, script)
	if err != nil {
		return "", false
	}
	return command[:f.ShimAt] + "PATH=" + shellWord(dir) + `:"$PATH" ` + command[f.ShimAt:], true
}

var taktExe = os.Executable

// writeShim writes script as name in a folder of the user's cache named
// after both, and returns the folder. The same command reuses it, and a new
// one clears out those unused for shimMaxAge.
var writeShim = func(name, script string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(name + "\x00" + script))
	dir := filepath.Join(cache, "takt", "shims", hex.EncodeToString(sum[:8]))
	path := filepath.Join(dir, name)
	if b, err := os.ReadFile(path); err == nil && string(b) == script {
		if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o111 == 0o111 {
			now := time.Now()
			_ = os.Chtimes(path, now, now)
			return dir, nil
		}
	}
	clearShims(filepath.Dir(dir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".shim-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.WriteString(script)
	cerr := tmp.Close()
	if err := firstErr(werr, cerr, os.Chmod(tmp.Name(), 0o755)); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return dir, nil
}

// shimMaxAge is how long a shim is kept after its last use: longer than an
// agent's line can still be running.
const shimMaxAge = 7 * 24 * time.Hour

// clearShims removes the folders under root whose shim is older than
// shimMaxAge.
func clearShims(root string) {
	dirs, _ := os.ReadDir(root)
	for _, d := range dirs {
		dir := filepath.Join(root, d.Name())
		files, _ := os.ReadDir(dir)
		old := len(files) > 0
		for _, f := range files {
			if info, err := f.Info(); err != nil || time.Since(info.ModTime()) < shimMaxAge {
				old = false
			}
		}
		if old {
			_ = os.RemoveAll(dir)
		}
	}
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
