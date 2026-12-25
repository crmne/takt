package coord

import (
	"context"
	"errors"
	"testing"
	"time"

	"takt.now/takt/internal/link"
)

// The mac-mini, 2026-12-25: put to sleep at 02:13:37, asked to wake at
// 02:14:13 and called awake at once, since its old link only dropped at
// 02:14:20. It came back at 02:15:17.
func TestAWakeDoesNotTakeASleepersOldLinkForItsReturn(t *testing.T) {
	c, _, _ := powerCoord(t)
	serveLink(t, c)
	_, token, err := c.joinLine(JoinOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c.probeFn = idleProbe
	joinWith(t, c, "mini", token)
	waitFor(t, "online", 30*time.Second, func() bool { m, _, _ := c.store.GetMachine("mini"); return m.Online && c.hub.Connected("mini") })
	m, _, _ := c.store.GetMachine("mini")

	if err := c.setAsleepSince("mini", time.Now()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if _, err := c.waitForWorker(ctx, m, time.Now(), nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("asleep behind its old link, the wake said it was back (%v)", err)
	}

	// Connecting again ends its sleep, and the wake.
	c.linkConnected("mini", link.Hello{Machine: "mini", OS: "darwin", Arch: "arm64"})
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := c.waitForWorker(ctx, m, time.Now(), nil); err != nil {
		t.Fatalf("connected again: %v", err)
	}
}
