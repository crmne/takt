package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// run takes no test or build as a preview, and no address where another
// server would be taken for it.
func TestRunRefusesWhatIsNoPreview(t *testing.T) {
	cs, _ := agentSession(t)
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"command": "go test ./...", "preview": true}, "looks like a test or a build"},
		{map[string]any{"command": "bin/dev", "preview": true, "preview_url": "nowhere:x"}, "isn't a port or an address"},
		{map[string]any{"command": "bin/dev", "preview": true, "preview_url": old.URL}, "already answers at " + old.URL},
	} {
		tc.args["work_dir"] = t.TempDir()
		if text, isErr := callText(t, cs, "run", tc.args); !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%v: %q %v, want %q", tc.args, text, isErr, tc.want)
		}
	}
}
