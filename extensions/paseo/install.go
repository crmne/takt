// Package paseo installs the Paseo plugin that ships with this Takt, so the
// plugin and the panel model it reads come from the same release.
package paseo

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"takt.now/takt/extensions/herdr/desktop"
)

//go:embed paseo-plugin.json OVERVIEW.md icon.png index.client.tsx index.server.ts client server shared
var files embed.FS

// The plugin ID in paseo-plugin.json, which Paseo uses for the installation.
const id = "takt"

// Configure copies the plugin into the user's configuration folder and
// installs it as a directory source of the local Paseo daemon, or removes
// both. Paseo's own setting still decides whether plugins run.
func Configure(install bool) error {
	// The plugin is copied to this computer, so it goes to the daemon here.
	if os.Getenv("PASEO_HOST") != "" {
		return fmt.Errorf("PASEO_HOST points the Paseo CLI at another daemon: unset it to change the Takt plugin of the daemon on this computer")
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	path := filepath.Join(base, "takt", "paseo")
	if !filepath.IsAbs(path) {
		return fmt.Errorf("need an absolute config folder")
	}
	// Keep an open panel's Refresh and other installs away, from the first
	// look at Paseo's list until it matches the files. The lock file stays.
	unlock, err := desktop.LockBundle(path)
	if err != nil {
		return err
	}
	defer unlock()
	existing, disabled, err := installed()
	// Without an answer from Paseo, removal still takes back the copied
	// files. A list that names another source stops both.
	if err != nil && (install || !errors.Is(err, errUnreachable)) {
		return err
	}
	listed := err == nil
	if existing != "" && !samePath(existing, path) {
		return fmt.Errorf("a different Takt plugin is already installed in Paseo from %s", existing)
	}
	err = desktop.SyncBundle(path, files, install, func() error {
		if existing != "" {
			return paseo("remove", id)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !install {
		fmt.Println("Removed Takt for Paseo")
		if !listed {
			fmt.Println("Paseo didn't answer: run paseo plugin remove takt if it still lists the plugin.")
		}
		return nil
	}
	// Paseo compiles a directory source when it loads it: reload after an
	// upgrade. A disabled plugin can't reload, and loads the new files when
	// it is turned on.
	if existing != "" && !disabled {
		err = paseo("reload", id)
	} else if existing == "" {
		// As "." from inside it: on Windows the CLI is a batch file, and
		// cmd.exe would read an & in the path as the end of the command.
		err = paseoIn(path, "install", ".")
	}
	if err != nil {
		return err
	}
	fmt.Printf("Installed Takt for Paseo in %s\n", path)
	if disabled {
		fmt.Println("Paseo has it turned off: turn it on in the host's Settings → Plugins to load this version.")
	} else {
		fmt.Println("Paseo runs it when Enable plugins is on in the host's Settings → Plugins.")
	}
	return nil
}

// Refresh brings an installed plugin to this build when the plugin itself runs
// Takt, so it follows an update of Takt. Other panels leave it alone: they may
// run another Takt, and the two would take turns reloading it. It stays quiet
// and doesn't wait. It installs nothing, and leaves edited files alone. Without
// a daemon or CLI to reload it, Paseo loads the new files when it next starts.
func Refresh() {
	if os.Getenv("TAKT_PASEO_PLUGIN") == "" {
		return
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return
	}
	if changed, err := desktop.UpdateBundle(filepath.Join(base, "takt", "paseo"), files); err != nil || !changed {
		return
	}
	c := exec.Command("paseo", "plugin", "reload", id)
	// The files are here, so the daemon to tell is too.
	c.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return strings.EqualFold(name, "PASEO_HOST") // Windows ignores its case
	})
	_ = c.Start()
}

func paseo(args ...string) error { return paseoIn("", args...) }

func paseoIn(dir string, args ...string) error {
	c := exec.Command("paseo", append([]string{"plugin"}, args...)...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("paseo plugin %s failed. Start the Paseo daemon and retry: %w\n%s", args[0], err, out)
	}
	return nil
}

func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}

// errUnreachable marks a paseo CLI that didn't run or failed: no daemon,
// or no CLI on PATH.
var errUnreachable = errors.New("install the Paseo CLI and start its daemon before adding the plugin")

// installed returns the folder of the Takt plugin the daemon has, if any,
// and whether Paseo has it, or all plugins, turned off.
func installed() (string, bool, error) {
	out, err := exec.Command("paseo", "plugin", "ls", "--json").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("%w\n%s", err, bytes.TrimSpace(exit.Stderr))
		}
		return "", false, fmt.Errorf("%w: %w", errUnreachable, err)
	}
	var plugins []struct {
		ID           string `json:"id"`
		Path         string `json:"path"`
		Status       string `json:"status"`
		Installation struct {
			Identity struct {
				Kind string `json:"kind"`
			} `json:"identity"`
		} `json:"installation"`
	}
	if json.Unmarshal(out, &plugins) != nil {
		return "", false, fmt.Errorf("cannot read the Paseo plugin list")
	}
	for _, p := range plugins {
		if p.ID == id {
			if kind := p.Installation.Identity.Kind; p.Path == "" || kind != "" && kind != "directory" {
				return "", false, fmt.Errorf("a Takt plugin from another source is already installed in Paseo")
			}
			return p.Path, p.Status == "disabled", nil
		}
	}
	return "", false, nil
}
