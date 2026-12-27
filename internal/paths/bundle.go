package paths

import (
	"os"
	"path/filepath"
	"strings"
)

// AppProgram is the program inside takt.app, the Mac build Homebrew
// installs (packaging/macos).
const AppProgram = "takt.app/Contents/MacOS/takt"

// Standalone is the program to copy or serve as a single file in exe's
// place: exe itself, or, for the one inside takt.app, the bare takt beside
// the bundle. The bundled program's signature covers the bundle's
// Info.plist, so a copy of it alone no longer verifies.
func Standalone(exe string) string {
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return exe
	}
	dir, ok := strings.CutSuffix(filepath.ToSlash(real), "/"+AppProgram)
	if !ok {
		return exe
	}
	bare := filepath.Join(filepath.FromSlash(dir), "takt")
	if st, err := os.Stat(bare); err != nil || !st.Mode().IsRegular() {
		return exe
	}
	return bare
}
