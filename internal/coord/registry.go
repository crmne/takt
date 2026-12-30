package coord

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"takt.now/takt/internal/model"
	"takt.now/takt/internal/paths"
	"takt.now/takt/internal/registry"
	"takt.now/takt/internal/worker"
)

// The coordinator serves its image registry at /v2/ on the workers' TLS
// port. A worker authenticates with its link token.

// registryDir is where the registry keeps blobs: in Takt's cache directory
// (TAKT_CACHE_DIR moves it, with the other things Takt can rebuild) for a
// coordinator with the usual state, beside the state for one given its own
// (a test, or a second coordinator on the machine).
func registryDir(stateDir string) string {
	if stateDir == DefaultStateDir() {
		return filepath.Join(paths.CacheDir(), "registry")
	}
	return filepath.Join(stateDir, "registry")
}

// RemoveRegistry deletes the images this machine kept as its fleet's
// registry, once it coordinates no more: no worker reads or cleans them.
func RemoveRegistry(stateDir string) error { return os.RemoveAll(registryDir(stateDir)) }

func (c *Coordinator) setUpRegistry(cfg Config) {
	dir := registryDir(cfg.StateDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "takt: no image registry (%v); workers build images themselves\n", err)
		return
	}
	c.registry = &registry.Server{
		Dir:       dir,
		FreeBytes: cfg.RegistryFreeBytes,
		Auth:      c.registryAuth,
		OnUse: func(machine, repo, tag string, pushed bool) {
			_ = c.store.RecordImageUse(repo, tag, machine, pushed, time.Now())
		},
		OnRemove: func(repo, tag string) { _ = c.store.ForgetImageTag(repo, tag) },
		InUse:    c.imagesInUse,
	}
	go c.registry.GC()
}

// imagesInUse lists, for each registry repository, the image builds that
// queued and running jobs (waiting, held, or being placed, too) will pull:
// garbage collection keeps their tags, so such a job never has to build an
// image the registry had.
func (c *Coordinator) imagesInUse() (map[string]map[string]bool, error) {
	jobs, err := c.store.ListJobsByStates(model.StateQueued, model.StateRunning)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]bool{}
	for _, j := range jobs {
		repo := j.BuiltImageRepo()
		if repo == "" || j.Container.ImageHash == "" {
			continue
		}
		if out[repo] == nil {
			out[repo] = map[string]bool{}
		}
		out[repo][j.Container.ImageHash] = true
	}
	return out, nil
}

// registryAuth names the machine behind a registry request's token.
func (c *Coordinator) registryAuth(r *http.Request) string {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if tok == "" {
		return ""
	}
	if c.tokens == nil {
		return ""
	}
	if c.tokens.oneJob(tok) {
		return "" // a job VM's token pulls and pushes no images
	}
	return c.tokens.machineFor(tok)
}

// CollectRegistryGarbage collects the registry's garbage, and removes the
// repository stores no job used for StoreMaxAge, hourly, as the workers
// tidy their disks.
func (c *Coordinator) CollectRegistryGarbage(ctx context.Context) {
	c.logCollectedStores()
	t := time.NewTicker(worker.DiskTidyEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if c.registry != nil {
				c.registry.GC()
			}
			c.logCollectedStores()
		}
	}
}
