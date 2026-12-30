//go:build !windows

package panel

import (
	"os"
	"syscall"
)

func prepareOutput(int) (func(), error) { return func() {}, nil }

const canRelaunch = true

// relaunch goes on as the program at path, in this process and terminal.
func relaunch(path string, args []string) error { return syscall.Exec(path, args, os.Environ()) }
