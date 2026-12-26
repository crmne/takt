package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"takt.now/takt/internal/coord"
	"takt.now/takt/internal/model"
)

const (
	// waitDefault is how long wait waits before it answers that the job
	// still runs: well under the 1800 s an MCP client such as Claude Code
	// gives a tool call that sends it nothing, in case it ignores progress.
	waitDefault = 540 * time.Second
	waitMax     = 1500 * time.Second
)

// progressEvery is how often wait sends a progress notification.
var progressEvery = 30 * time.Second

// waitForJob is the wait tool: the job's result when it ends within the
// timeout, else its progress and that it still runs.
func waitForJob(ctx context.Context, client *coord.Client, req *mcp.CallToolRequest, in WaitInput) (*mcp.CallToolResult, any, error) {
	timeout := waitDefault
	if in.TimeoutSeconds > 0 {
		timeout = min(time.Duration(in.TimeoutSeconds)*time.Second, waitMax)
	}
	start := time.Now()
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stop := sendProgress(wctx, client, req, in.JobID, start)
	j, err := client.Wait(wctx, in.JobID)
	stop()
	if err != nil {
		if ctx.Err() == nil && errors.Is(wctx.Err(), context.DeadlineExceeded) {
			return stillRunning(ctx, client, in.JobID, time.Since(start)), nil, nil
		}
		return nil, nil, err
	}
	return jsonResult(finishedAnswer(ctx, client, j)), nil, nil
}

// finishedAnswer is what run and wait answer for a job that ended: what
// the CLI prints (its state, exit code, machine, what it used, hints and
// the end of its log), with its artifacts written to its checkout, never
// the whole job record.
func finishedAnswer(ctx context.Context, client *coord.Client, j model.Job) map[string]any {
	logs, _ := client.Logs(ctx, j.ID)
	out := map[string]any{
		"job_id":        j.ID,
		"state":         j.State,
		"exit_code":     j.ExitCode,
		"machine":       j.Where(),
		"usage_summary": j.UsageSummary(),
		"log_tail":      jobTail(logs, 60, 60),
	}
	if execution := j.Execution(); execution != "" {
		out["execution"] = execution
	}
	if j.Reason != "" {
		out["reason"] = j.Reason
	}
	if j.SizingHint != "" {
		out["sizing_hint"] = j.SizingHint
	}
	if len(j.FailHints) > 0 {
		out["hints"] = j.FailHints
	}
	if a := deliverArtifacts(ctx, client, j); len(a) > 0 {
		out["artifacts"] = a
	}
	return out
}

// pendingAnswer is what run answers for a job still queued or running:
// where it runs or why it waits, and to call wait for the result.
func pendingAnswer(ctx context.Context, client *coord.Client, j model.Job) map[string]any {
	if cur, ok := currentJob(ctx, client, j.ID); ok {
		j = cur
	}
	out := map[string]any{
		"job_id":         j.ID,
		"completion_uri": completionURI,
		"next":           "call wait with this job_id for the result",
	}
	putProgress(out, j)
	if j.AttachedTo != "" && j.Reason != "" {
		out["reason"] = j.Reason
	}
	if j.SizingHint != "" {
		out["sizing_hint"] = j.SizingHint
	}
	return out
}

// previewWait is how long run waits for a preview's page: under the minute
// some clients give a tool call.
var previewWait = 50 * time.Second

// previewAnswer is what run answers for a preview: its url once the page
// answers, how it ended, or that nobody should be given an address yet.
func previewAnswer(ctx context.Context, client *coord.Client, j model.Job, at string) map[string]any {
	if at != "" {
		at, _ = coord.ParsePreviewAddress(at) // submitJob took it
	}
	wctx, cancel := context.WithTimeout(ctx, previewWait)
	defer cancel()
	page, err := client.AwaitPreview(wctx, j.ID, at, coord.PreviewBoot)
	var ended *coord.PreviewEnded
	if errors.As(err, &ended) {
		return finishedAnswer(ctx, client, ended.Job)
	}
	out := pendingAnswer(ctx, client, j)
	if err != nil {
		out["next"] = "its page doesn't answer yet, so give nobody an address: call logs with until, a pattern for its ready line, and check the address it names. Cancel the job if it isn't needed"
		return out
	}
	out["url"] = page.URL
	out["next"] = "the page answers: give the person this url. The server keeps running; cancel it with this job_id when they are done"
	if page.Status >= 400 {
		out["http_status"] = page.Status
		out["next"] = "the page answers with an error: read logs and fix it before you give the person this url"
	}
	return out
}

// stillRunning answers a wait that timed out: where the job is and the
// last lines of its log, and to call wait again.
func stillRunning(ctx context.Context, client *coord.Client, id string, waited time.Duration) *mcp.CallToolResult {
	out := map[string]any{
		"job_id": id,
		"state":  "running",
		"next":   fmt.Sprintf("still not finished after %s of waiting: call wait again with this job_id", waited.Round(time.Second)),
	}
	if j, ok := currentJob(ctx, client, id); ok {
		putProgress(out, j)
	}
	if logs, err := client.Logs(ctx, id); err == nil && logs != "" {
		out["log_tail"] = jobTail(logs, 15, 5)
	}
	return jsonResult(out)
}

// sendProgress sends the caller a progress notification every
// progressEvery while wait waits, when its request asked for them (a
// progress token): a client then knows the call is alive. stop ends it.
func sendProgress(ctx context.Context, client *coord.Client, req *mcp.CallToolRequest, id string, start time.Time) (stop func()) {
	if req == nil || req.Session == nil || req.Params == nil || req.Params.GetProgressToken() == nil {
		return func() {}
	}
	token := req.Params.GetProgressToken()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(progressEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			msg := fmt.Sprintf("job %s: waited %s", id, time.Since(start).Round(time.Second))
			if j, ok := currentJob(ctx, client, id); ok {
				msg = progressLine(j, time.Now())
			}
			_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
				ProgressToken: token,
				Progress:      time.Since(start).Seconds(),
				Message:       msg,
			})
		}
	}()
	return func() { cancel(); <-done }
}

// currentJob is the job as status shows it while queued or running.
func currentJob(ctx context.Context, client *coord.Client, id string) (model.Job, bool) {
	st, err := client.Status(ctx)
	if err != nil {
		return model.Job{}, false
	}
	for _, list := range [][]model.Job{st.Running, st.Queued} {
		for _, j := range list {
			if j.ID == id {
				return j, true
			}
		}
	}
	return model.Job{}, false
}

// Keep the full reason separately. A short progress line can cut off
// the action needed to wake a machine or fix a missing prerequisite.
func putProgress(out map[string]any, j model.Job) {
	out["state"] = j.State
	out["progress"] = progressLine(j, time.Now())
	if j.State == model.StateQueued && j.WaitReason != "" {
		out["wait_reason"] = j.WaitReason
	}
}

// progressLine says where a job is: running on a machine for how long, or
// queued and why.
func progressLine(j model.Job, now time.Time) string {
	return clip(model.JobLine(j, true, now))
}
