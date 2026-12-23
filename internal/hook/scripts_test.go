package hook

import (
	"testing"
)

// The hook never opens a script to see what it starts: bash ci.sh and
// ./bin/ci run as typed, even when the script runs a test suite, until the
// project lists them under move: in takt.yml.
func TestScriptsMoveOnlyWhenListed(t *testing.T) {
	files := map[string]string{
		"ci.sh":   "#!/bin/sh\ncargo test\n",
		"bin/ci":  "#!/bin/sh\nbin/rails test test/system\n",
		"shot.js": "const { chromium } = require('playwright');\nchromium.launch();\n",
	}
	cmds := []string{"bash ci.sh", "./bin/ci", "node shot.js"}

	files["takt.yml"] = "hook: deny\n"
	plain := gitRepo(t, "plain", files)
	for _, cmd := range cmds {
		if f, _, _, _ := deniedCommand(cmd, plain, nil); f != nil {
			t.Errorf("%s: moved without move: (%+v)", cmd, f)
		}
	}
	// A heredoc it writes and runs on the same line isn't read either.
	if f, _, _, _ := deniedCommand("cat > run.sh <<'EOF'\ncargo test\nEOF\nbash run.sh", plain, nil); f != nil {
		t.Errorf("a script written on the line was read: %+v", f)
	}

	files["takt.yml"] = "move: [bash ci.sh, bin/ci, node shot.js]\nhook: deny\n"
	listed := gitRepo(t, "listed", files)
	for _, cmd := range cmds {
		if f, _, _, _ := deniedCommand(cmd, listed, nil); f == nil || f.Run != cmd {
			t.Errorf("%s: not moved with move: (%+v)", cmd, f)
		}
	}
}
