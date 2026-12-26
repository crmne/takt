//go:build !linux

package coord

// jobListeners can't tell what a job listens on here: its log says, or the
// person who starts it does (--preview=PORT).
func jobListeners(string) ([]listener, bool) { return nil, false }
