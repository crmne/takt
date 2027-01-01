package panel

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"takt.now/takt/extensions/herdr/desktop"
)

//go:embed tui/herdr-plugin.toml
var files embed.FS

func Configure(target string, install bool) error {
	var errs []error
	for _, kind := range []string{"desktop", "tui"} {
		if target != "" && target != kind {
			continue
		}
		if target == "" && kind == "tui" {
			if _, err := exec.LookPath("herdr"); errors.Is(err, exec.ErrNotFound) {
				if install {
					fmt.Fprintln(os.Stderr, "Herdr TUI is missing. Run takt panel install tui when it is available.")
				}
				continue
			}
		}
		if err := configure(kind, install); err != nil {
			errs = append(errs, fmt.Errorf("Herdr %s: %w", kind, err))
		}
	}
	return errors.Join(errs...)
}

func configure(kind string, install bool) error {
	if kind == "desktop" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		path, err := desktop.Configure(home, install)
		if err != nil {
			return err
		}
		if install {
			fmt.Printf("Installed Takt for Herdr desktop in %s\n", path)
		} else {
			fmt.Println("Removed Takt for Herdr desktop")
		}
		return nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	path := filepath.Join(base, "takt", "herdr-tui")
	source := "tui"
	if !filepath.IsAbs(path) {
		return fmt.Errorf("need an absolute config folder")
	}
	bundle, err := fs.Sub(files, source)
	if err != nil {
		return err
	}
	// Keep an open panel's Refresh and other installs away, from the first
	// look at Herdr's list until it matches the files. The lock file stays.
	unlock, err := desktop.LockBundle(path)
	if err != nil {
		return err
	}
	defer unlock()
	existing, err := linkedPlugin()
	if err != nil {
		return err
	}
	linked := existing != ""
	if linked && filepath.Clean(existing) != path {
		return fmt.Errorf("a different Takt plugin is already linked at %s", existing)
	}
	if err := desktop.SyncBundle(path, bundle, install, func() error {
		if linked {
			return plugin("unlink", "takt")
		}
		return nil
	}); err != nil {
		return err
	}
	if install && !linked {
		if err := plugin("link", path, "--enabled"); err != nil {
			return err
		}
	}
	if install {
		fmt.Printf("Installed Takt for Herdr %s in %s\n", kind, path)
	} else {
		fmt.Printf("Removed Takt for Herdr %s\n", kind)
	}
	return nil
}

// Refresh brings the panels installed for this user to this build. The
// panels run it as they load, so an update reaches them even when Takt's
// services run under another account. It installs no terminal plugin that
// isn't there, and leaves edited and uninstalled panels alone.
func Refresh() {
	if home, err := os.UserHomeDir(); err == nil {
		_ = desktop.Ensure(home)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return
	}
	if bundle, err := fs.Sub(files, "tui"); err == nil {
		_, _ = desktop.UpdateBundle(filepath.Join(base, "takt", "herdr-tui"), bundle)
	}
}

func plugin(args ...string) error {
	c := exec.Command("herdr", append([]string{"plugin"}, args...)...)
	if err := c.Run(); err != nil {
		return fmt.Errorf("herdr plugin %s failed. Start Herdr TUI and retry: %w", args[0], err)
	}
	return nil
}

func linkedPlugin() (string, error) {
	out, err := exec.Command("herdr", "plugin", "list", "--json").Output()
	if err != nil {
		return "", fmt.Errorf("install Herdr TUI before linking its plugin: %w", err)
	}
	var resp struct {
		Result struct {
			Plugins []struct {
				ID   string `json:"plugin_id"`
				Root string `json:"plugin_root"`
			}
		}
	}
	if json.Unmarshal(out, &resp) != nil || resp.Result.Plugins == nil {
		return "", fmt.Errorf("cannot read the Herdr TUI plugin list")
	}
	for _, p := range resp.Result.Plugins {
		if p.ID == "takt" {
			if p.Root == "" {
				return "", fmt.Errorf("a Takt plugin is already registered")
			}
			return p.Root, nil
		}
	}
	return "", nil
}
