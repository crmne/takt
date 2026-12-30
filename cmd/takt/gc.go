package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"takt.now/takt/internal/coord"
	"takt.now/takt/internal/paths"
	"takt.now/takt/internal/scratch"
	"takt.now/takt/internal/worker"
)

// takt gc removes the scratch folders of agent sessions long over (the
// session hook gives each session one), and says which it kept because a
// checkout in them holds work that is on no remote.

type gcOptions struct {
	dry, quiet, asJSON, worktrees, cache *bool
}

func defineGCFlags(fs *flag.FlagSet) gcOptions {
	return gcOptions{
		dry:       fs.Bool("dry-run", false, "Say what would go, and remove nothing"),
		quiet:     fs.Bool("quiet", false, "Print nothing"),
		asJSON:    defineJSONFlag(fs),
		worktrees: fs.Bool("worktrees", false, "Also remove finished Claude Code agent worktrees in this repository"),
		cache:     fs.Bool("cache", false, "Also clean this machine's unused Takt project caches"),
	}
}

func runGC(stateDir string, args []string) {
	fs := newFlags("gc")
	o := defineGCFlags(fs)
	parseFlags("gc", fs, args)
	noArgs("gc", fs.Args())
	root := scratch.Root(os.Getenv)
	now := time.Now()
	active := sync.OnceValues(func() (map[string]bool, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, err := coord.NewClient(stateDir).Status(ctx)
		if err != nil {
			return nil, err
		}
		jobs := map[string]bool{}
		for _, j := range append(st.Running, st.Queued...) {
			jobs[j.ID] = true
		}
		return jobs, nil
	})
	swept := scratch.SweepWithJobs(root, now, *o.dry, active)
	var worktrees []scratch.Swept
	if *o.worktrees {
		dir, err := os.Getwd()
		if err != nil {
			fatal(err)
		}
		worktrees, err = scratch.SweepWorktrees(dir, now, *o.dry)
		if err != nil {
			fatal(fmt.Errorf("sweep agent worktrees in this repository: %w", err))
		}
	}
	var cache *worker.CacheSweep
	if *o.cache {
		var log io.Writer = os.Stdout
		if *o.quiet || *o.asJSON {
			log = io.Discard
		}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Minute)
		result, err := worker.SweepProjectCaches(ctx, log, *o.dry)
		cancel()
		if err != nil {
			fatal(err)
		}
		cache = &result
	}
	home, _ := os.UserHomeDir()
	cleaned, err := cleanupCommand(os.Getenv("TAKT_CLEANUP_COMMAND"), []string{root, home}, *o.dry, paths.DiskSpace)
	if err != nil && !*o.quiet {
		fatal(err)
	}
	switch {
	case *o.quiet:
	case *o.asJSON:
		if swept == nil {
			swept = []scratch.Swept{}
		}
		printJSON(struct {
			Root      string             `json:"root"`
			DryRun    bool               `json:"dry_run"`
			Folders   []scratch.Swept    `json:"folders"`
			Worktrees []scratch.Swept    `json:"worktrees,omitempty"`
			Cache     *worker.CacheSweep `json:"cache,omitempty"`
			Cleanup   string             `json:"cleanup,omitempty"`
		}{root, *o.dry, swept, worktrees, cache, cleaned})
	default:
		if cleaned != "" {
			fmt.Println(cleaned)
		}
		removed := "removed"
		if *o.dry {
			removed = "would remove"
		}
		for _, s := range append(swept, worktrees...) {
			if s.Removed {
				fmt.Printf("takt: %s %s\n", removed, s.Dir)
			} else {
				fmt.Printf("takt: kept %s: %s%s\n", s.Dir, s.Kept, clearedText(s, *o.dry))
			}
		}
		if len(swept) == 0 && len(worktrees) == 0 && cache == nil && cleaned == "" {
			fmt.Println("takt: nothing to remove: no session's scratch folder in " + root + " is past its time")
		}
		if cache != nil && *o.dry {
			for _, candidate := range cache.Candidates {
				fmt.Printf("takt: cache eligible for cleanup: %s\n", candidate)
			}
		}
	}
}

// clearedText says what went, or goes later, from a folder kept for its work.
func clearedText(s scratch.Swept, dry bool) string {
	name := filepath.Base(s.Dir)
	switch {
	case len(s.Cleared) > 0 && dry:
		list, more := s.Cleared, ""
		if len(list) > 20 {
			list, more = list[:20], fmt.Sprintf("\n    and %d more (--json lists them all)", len(list)-20)
		}
		return fmt.Sprintf("\n  would clear %d other folders in it, or keep all with takt sessions keep %s:\n    %s", len(s.Cleared), name, strings.Join(list, "\n    ")) + more
	case len(s.Cleared) > 0:
		return fmt.Sprintf("; cleared %d other folders in it", len(s.Cleared))
	case s.ClearsAt != nil:
		return fmt.Sprintf("; the rest of it goes from %s, unless you run takt sessions keep %s", s.ClearsAt.Local().Format("2 Jan"), name)
	}
	return ""
}

// sweepScratch starts takt gc --quiet on its own, so the session hook
// that calls it doesn't wait for folders of many gigabytes to go.
func sweepScratch() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, "gc", "--quiet")
	detach(cmd)
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}
