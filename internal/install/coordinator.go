package install

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// RemoveCoordinator stops and removes the coordinator's service this person
// set up for themselves; the worker's stays.
func RemoveCoordinator() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	var unit string
	switch runtime.GOOS {
	case "linux":
		dir, err := userUnitDir(home)
		if err != nil {
			return err
		}
		unit = filepath.Join(dir, "takt.service")
		if _, err := os.Stat(unit); err != nil {
			return nil
		}
		if out, err := exec.Command("systemctl", "--user", "disable", "--now", "takt.service").CombinedOutput(); err != nil {
			return fmt.Errorf("stopping the coordinator: %v: %s", err, out)
		}
	case "darwin":
		const label = "now.takt.coordinator"
		_ = exec.Command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).Run()
		unit = filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	default:
		return fmt.Errorf("Takt can't turn a coordinator into a worker on %s", runtime.GOOS)
	}
	if err := os.Remove(unit); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
