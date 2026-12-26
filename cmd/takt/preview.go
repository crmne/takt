package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"takt.now/takt/internal/coord"
	"takt.now/takt/internal/model"
)

// previewFlag is --preview, or --preview=ADDRESS.
type previewFlag struct {
	on   bool
	addr string // the page's address; "" finds it
}

func (p *previewFlag) String() string { return p.addr }

// IsBoolFlag lets --preview stand alone: what follows it is never its value.
func (p *previewFlag) IsBoolFlag() bool { return true }

func (p *previewFlag) Set(s string) error {
	p.addr = ""
	// 1 and 0 are ports nobody means.
	if on, err := strconv.ParseBool(s); err == nil {
		p.on = on
		return nil
	}
	addr, err := coord.ParsePreviewAddress(s)
	p.on, p.addr = err == nil, addr
	return err
}

// takenAddress says why a preview can't be at addr: something answers there
// already, and the person would be shown that.
func takenAddress(addr string) string {
	if addr == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if coord.PreviewAnswers(ctx, addr) == 0 {
		return ""
	}
	return fmt.Sprintf("something already answers at %s, so nobody could tell your preview from it. takt status lists your jobs: stop the old one with takt cancel, or use another port", addr)
}

// awaitPreview waits until preview j's page answers, prints its address,
// alone, on stdout, and leaves the job running.
func awaitPreview(stateDir string, j model.Job, addr string) {
	client := coord.NewClient(stateDir)
	stopSaying := sayWhyItWaits(stateDir, j.ID, noOneWatches())
	stopCtrlC := cancelOnCtrlC(stateDir, j.ID)
	page, err := client.AwaitPreview(context.Background(), j.ID, addr, coord.PreviewBoot)
	stopCtrlC()
	stopSaying()
	if err == nil {
		fmt.Fprintln(os.Stderr, previewUpLine(j, page))
		fmt.Println(page.URL)
		return
	}
	code := 1
	var ended *coord.PreviewEnded
	switch {
	case errors.As(err, &ended):
		if ended.Job.ExitCode > 0 {
			code = ended.Job.ExitCode
		}
		fmt.Fprintln(os.Stderr, "takt: "+err.Error())
	case errors.Is(err, coord.ErrPreviewSilent):
		_ = client.Cancel(context.Background(), j.ID)
		fmt.Fprintln(os.Stderr, previewSilentLine(j, addr))
	default:
		fatal(jobErr(j.ID, err))
	}
	if logs, err := client.Logs(context.Background(), j.ID); err == nil && logs != "" {
		fmt.Fprintf(os.Stderr, "takt: the end of its log:\n%s\n", tailOf(logs, 20))
	}
	os.Exit(code)
}

func previewUpLine(j model.Job, page coord.Preview) string {
	line := fmt.Sprintf("takt: %s is up", j.ID)
	if page.Status >= 400 {
		line += fmt.Sprintf(", and its page answers with an error (HTTP %d): look at it before you show it to anyone", page.Status)
	}
	line += ". It keeps running"
	if j.TimeoutSec > 0 {
		line += " for up to " + strings.TrimSuffix((time.Duration(j.TimeoutSec)*time.Second).String(), "0m0s")
	}
	return line + "; stop it with takt cancel " + j.ID
}

func previewSilentLine(j model.Job, addr string) string {
	where := "no page of it answered"
	next := "If it listens where Takt can't see it, such as in a container, give the port: --preview=3000"
	if addr != "" {
		where = addr + " didn't answer"
		next = "Check that this is where it listens"
	}
	return fmt.Sprintf("takt: %s ran for %d minutes and %s, so Takt stopped it. %s", j.ID, int(coord.PreviewBoot.Minutes()), where, next)
}
