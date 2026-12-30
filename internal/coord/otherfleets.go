package coord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"takt.now/takt/internal/discover"
	"takt.now/takt/internal/link"
	"takt.now/takt/internal/model"
)

// Two coordinators on one network are mostly one fleet split by accident:
// the machine that ran it was off when a new one was started, and came back.
// Each looks for others and says so (takt status, the dashboard), until one
// is merged into the other (takt fleet merge) or they are kept apart on
// purpose (takt fleet separate).

const (
	otherFleetsEvery  = 10 * time.Minute
	otherFleetsForget = 35 * time.Minute // three looks missed
	maxOtherFleets    = 8                // anyone on the network can announce one
)

type otherFleets struct {
	mu    sync.Mutex
	found map[string]otherFleet // by key pin
}

type otherFleet struct {
	name, addr string
	seen       time.Time
}

// findFleets looks for coordinators on the local network. Tests replace it.
var findFleets = func(ctx context.Context) []discover.Coordinator {
	bctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ads, _ := discover.Browse(bctx, 3*time.Second)
	var out []discover.Coordinator
	for _, ad := range ads {
		for _, a := range ad.Addrs {
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			got, err := discover.Probe(pctx, net.JoinHostPort(a, strconv.Itoa(ad.Port)))
			cancel()
			if err == nil && (ad.TXT["pin"] == "" || ad.TXT["pin"] == got.Pin) {
				out = append(out, got)
				break
			}
		}
	}
	return out
}

// WatchOtherFleets looks for other coordinators on the local network until
// ctx ends.
func (c *Coordinator) WatchOtherFleets(ctx context.Context) {
	if os.Getenv("TAKT_NO_ADVERTISE") == "1" {
		return
	}
	wait := 20 * time.Second // once this one's own start is over
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		c.lookForFleets(ctx, time.Now())
		wait = otherFleetsEvery
	}
}

// fleetName is what this coordinator calls itself on the network: its
// machine's name in the fleet, or its host name before that joined.
func (c *Coordinator) fleetName() string {
	if name := c.selfName(); name != "" {
		return name
	}
	host, _ := os.Hostname()
	return host
}

func (c *Coordinator) lookForFleets(ctx context.Context, now time.Time) {
	found := findFleets(ctx)
	o := &c.others
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.found == nil {
		o.found = map[string]otherFleet{}
	}
	for _, f := range found {
		_, known := o.found[f.Pin]
		if f.Pin == c.linkPin || !machineName.MatchString(f.Name) || !known && len(o.found) >= maxOtherFleets {
			continue
		}
		if !known {
			fmt.Fprintf(os.Stderr, "takt: %s (%s) runs a fleet of its own on this network\n", f.Name, f.Addr)
		}
		o.found[f.Pin] = otherFleet{name: f.Name, addr: f.Addr, seen: now}
	}
	for pin, f := range o.found {
		if now.Sub(f.seen) > otherFleetsForget {
			delete(o.found, pin)
		}
	}
}

func (c *Coordinator) separatePath() string { return filepath.Join(c.stateDir, "separate-fleets.json") }

// separateFleets are the key pins of the fleets kept apart on purpose.
func (c *Coordinator) separateFleets() []string {
	var pins []string
	if data, err := os.ReadFile(c.separatePath()); err == nil {
		_ = json.Unmarshal(data, &pins)
	}
	return pins
}

// OtherFleets are the fleets status warns of, by name.
func (c *Coordinator) OtherFleets() []model.OtherFleet {
	o := &c.others
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.found) == 0 {
		return nil
	}
	apart := c.separateFleets()
	var out []model.OtherFleet
	for pin, f := range o.found {
		if !slices.Contains(apart, pin) {
			out = append(out, model.OtherFleet{Name: f.name, Addr: f.addr, MergeCommand: "takt fleet merge " + c.fleetName(), Here: c.fleetName()})
		}
	}
	slices.SortFunc(out, func(a, b model.OtherFleet) int { return bytes.Compare([]byte(a.Name+a.Addr), []byte(b.Name+b.Addr)) })
	return out
}

// KeepSeparate stops the warning about the fleet that which names: its
// coordinator's name, or its key pin (the installer knows that).
func (c *Coordinator) KeepSeparate(which string) error {
	o := &c.others
	o.mu.Lock()
	defer o.mu.Unlock()
	pins := c.separateFleets()
	named := false
	add := func(pin string) {
		named = true
		if !slices.Contains(pins, pin) {
			pins = append(pins, pin)
		}
	}
	if strings.HasPrefix(which, "sha256//") {
		add(which)
	}
	for pin, f := range o.found {
		if f.name == which {
			add(pin)
		}
	}
	if !named {
		return fmt.Errorf("no other fleet named %q was found on this network (takt status names those that were)", which)
	}
	data, _ := json.Marshal(pins)
	return os.WriteFile(c.separatePath(), data, 0o600)
}

// MoveWorkers tells joined workers to join another coordinator: each checks
// that it reaches it, and stays here when it doesn't. The answer has what
// kept a machine, "" for one that went.
func (c *Coordinator) MoveWorkers(ctx context.Context, to map[string]link.WorkerConfig) map[string]string {
	out := map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for name, cfg := range to {
		wg.Go(func() {
			why := ""
			if name == c.selfName() {
				why = "it runs this coordinator"
			} else if m, ok, _ := c.store.GetMachine(name); !ok || !c.hub.Connected(name) {
				why = "it isn't connected"
			} else {
				mctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				if err := c.remoteFor(m).MoveTo(mctx, cfg); err != nil {
					why = err.Error()
				}
			}
			mu.Lock()
			out[name] = why
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}

// MoveTo has the worker join another coordinator in place of this one.
func (r remote) MoveTo(ctx context.Context, cfg link.WorkerConfig) error {
	if cfg.Token == "" || cfg.Pin == "" || len(cfg.Addresses()) == 0 {
		return errors.New("the other fleet let it join without a token")
	}
	body, _ := json.Marshal(cfg)
	return r.hub.Call(ctx, r.name, []string{"move-to"}, bytes.NewReader(body), nil, nil)
}
