package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"takt.now/takt/internal/scratch"
	"takt.now/takt/internal/sessions"
)

func runSessions(args []string) {
	fs := newFlags("sessions")
	jsonOutput := defineJSONFlag(fs)
	parseFlags("sessions", fs, args)
	if fs.NArg() == 2 && (fs.Arg(0) == "keep" || fs.Arg(0) == "release") && !*jsonOutput {
		dir, err := scratch.Keep(scratch.Root(os.Getenv), fs.Arg(1), fs.Arg(0) == "keep")
		if err != nil {
			fatal(err)
		}
		if fs.Arg(0) == "keep" {
			fmt.Printf("takt: keeping all of %s, until takt sessions release %s\n", dir, filepath.Base(dir))
		} else {
			fmt.Printf("takt: %s goes when its time comes\n", dir)
		}
		return
	}
	noArgs("sessions", fs.Args())
	rows, err := sessions.List(scratch.Root(os.Getenv))
	if err != nil {
		fatal(err)
	}
	if *jsonOutput {
		printJSON(map[string]any{"sessions": rows})
		return
	}
	if len(rows) == 0 {
		fmt.Println("No agent sessions on this host.")
		return
	}
	for _, s := range rows {
		state := "retained"
		if s.Active {
			state = "active"
			if s.Protected {
				state = "protected"
			}
		}
		if s.Keep {
			state = "kept"
		}
		fmt.Printf("%-10s %-13s %7d %q%s\n", state, strconv.Quote(s.Agent), s.PID, s.Scratch, whenItGoes(s, time.Now()))
	}
}

// whenItGoes says what a sweep does next with a session's folder.
func whenItGoes(s sessions.Session, now time.Time) string {
	day := func(t time.Time) string { return t.Local().Format("2 Jan") }
	switch {
	case s.Expires == nil:
		return ""
	case now.Before(*s.Expires):
		return "  goes from " + day(*s.Expires) + "; with unsaved work, all but that from " + day(*s.Clears)
	case now.Before(*s.Clears):
		return "  goes unless it has unsaved work; all but that from " + day(*s.Clears)
	}
	return "  only unsaved work and loose files stay"
}
