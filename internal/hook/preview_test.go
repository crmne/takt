package hook

import (
	"strings"
	"testing"
)

// An agent that starts a server is told how to show it to someone.
func TestAMovedServerMentionsPreview(t *testing.T) {
	for kind, want := range map[string]bool{kindServer: true, kindTest: false, kindDatabase: false} {
		f := &Finding{Kind: kind, What: "x", Run: "x"}
		for name, text := range map[string]string{"notice": MovedNotice(f), "context": movedContext(f), "reason": Reason(f, "app")} {
			if strings.Contains(text, "takt run --preview") != want {
				t.Errorf("%s for %s: %s", name, kind, text)
			}
		}
	}
}
