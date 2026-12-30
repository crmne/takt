package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"takt.now/takt/internal/discover"
	"takt.now/takt/internal/link"
)

// endWorker ends this worker once its answer is out; the service
// manager starts one that reads the new config. Tests replace it.
var endWorker = func() {
	time.AfterFunc(time.Second, func() { os.Exit(1) })
}

// moveTo makes this machine a worker of another coordinator, when its own
// says so (takt fleet merge). It checks first that it reaches the other
// one, by its key: a machine on a network that one isn't on stays.
func moveTo(ctx context.Context, in io.Reader) error {
	var to link.WorkerConfig
	if err := json.NewDecoder(io.LimitReader(in, 64<<10)).Decode(&to); err != nil || to.Token == "" || to.Pin == "" {
		return errors.New("that names no coordinator to move to")
	}
	was, err := loadLinkConfig()
	if err != nil {
		return err
	}
	if os.Getenv(ephemeralEnv) != "" {
		return errors.New("a job's own VM belongs to its job")
	}
	reached := ""
	for _, u := range to.Addresses() {
		uctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err = discover.NameAt(uctx, u, to.Pin)
		cancel()
		if err == nil {
			reached = u
			break
		}
	}
	if reached == "" {
		return fmt.Errorf("it doesn't reach the other coordinator at %s: %v", strings.Join(to.Addresses(), ", "), err)
	}
	now := was
	now.URL, now.URLs, now.Token, now.Pin, now.Name = reached, to.Addresses(), to.Token, to.Pin, was.Name
	now.Coordinator, now.Previous = "", ""
	if err := storeLinkConfig(linkConfigPath(), now); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "takt worker: %s moves to the fleet at %s\n", now.Name, reached)
	endWorker()
	return nil
}
