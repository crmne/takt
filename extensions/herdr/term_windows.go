package panel

import "golang.org/x/sys/windows"

// x/term sets virtual input. A native console also needs virtual output.
func prepareOutput(fd int) (func(), error) {
	h := windows.Handle(fd)
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return nil, err
	}
	if err := windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		return nil, err
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }, nil
}

// Windows can't replace a process in its terminal: reopen the panel there.
const canRelaunch = false

func relaunch(string, []string) error { return nil }
