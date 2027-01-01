package main

import (
	"context"
	"fmt"
	"time"

	panel "takt.now/takt/extensions/herdr"
	"takt.now/takt/extensions/paseo"
	"takt.now/takt/internal/accounts"
	"takt.now/takt/internal/coord"
)

func runPanel(stateDir string, args []string) {
	fs := newFlags("panel")
	json := defineJSONFlag(fs)
	demo := fs.Bool("demo", false, "Show synthetic data and disable account changes")
	parseFlags("panel", fs, args)
	view := "accounts"
	if fs.NArg() != 0 {
		view = fs.Arg(0)
	}
	switch view {
	case "device-login":
		if *json || *demo || fs.NArg() != 3 {
			fatal(usageErr("panel", "choose a provider and profile for interactive sign-in"))
		}
		if err := accounts.DeviceLogin(fs.Arg(1), fs.Arg(2)); err != nil {
			fatal(err)
		}
	case "up", "down", "retry", "dismiss":
		if *json || *demo || fs.NArg() != 2 {
			fatal(usageErr("panel", "choose a machine to move or an event number"))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := coord.NewClient(stateDir).PanelAction(ctx, view, fs.Arg(1)); err != nil {
			fatal(err)
		}
	case "install", "uninstall":
		if *json || *demo || fs.NArg() > 2 || (fs.NArg() == 2 && fs.Arg(1) != "desktop" && fs.Arg(1) != "tui" && fs.Arg(1) != "paseo") {
			fatal(usageErr("panel", "choose desktop, tui or paseo, or omit the target for both Herdr clients"))
		}
		var err error
		if fs.Arg(1) == "paseo" {
			err = paseo.Configure(view == "install")
		} else {
			err = panel.Configure(fs.Arg(1), view == "install")
		}
		if err != nil {
			fatal(err)
		}
	case "accounts", "fleet":
		if fs.NArg() > 1 {
			fatal(usageErr("panel", "choose one view"))
		}
		if !*demo {
			panel.Refresh()
			paseo.Refresh()
		}
		if err := panel.Run(stateDir, view, *demo, *json); err != nil {
			fatal(err)
		}
	default:
		fatal(usageErr("panel", fmt.Sprintf("unknown view %q", view)))
	}
}
