package coord

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"takt.now/takt/internal/model"
)

// A preview (takt run --preview) is a server someone is waiting to look at:
// a --here job that starts at once, however busy the machine is with other
// jobs (sched's refusePreview), and whose address is given only once its
// page answers.

const (
	// PreviewTimeout is how long a preview runs unless it says otherwise:
	// a working day, since the person looks when they get to it.
	PreviewTimeout = 12 * 60 * 60
	// PreviewBoot is how long a started preview has to answer.
	PreviewBoot = 5 * time.Minute
)

// makeServes is make with a target that starts a server, and only that one:
// any other use of make counts as a build (testOrBuild).
var makeServes = regexp.MustCompile(`\bmake(?:\s+(?:-[CfIo]\s+\S+|-\S+|\w+=\S+))*\s+(?:serve|server|dev|start|run|preview|watch|up)(?:\s+\w+=\S+)*\s*($|[;&|)])`)

// refusePreview says why j can't be a preview: it wouldn't run on the
// person's machine, or it is a test or a build, which would jump the queue.
func refusePreview(j model.Job) string {
	switch {
	case !j.Here:
		return "a preview runs on the machine it was asked for on, in the checkout as it is: submit it with here too"
	case testOrBuild.MatchString(makeServes.ReplaceAllString(plainWords(j.Command), "$1")):
		return "a preview is a server someone is about to look at, and this looks like a test or a build. Run that without --preview, then preview what it made"
	}
	return ""
}

// ParsePreviewAddress reads the address of --preview=ADDRESS: a port, a
// host and port, or a URL.
func ParsePreviewAddress(s string) (string, error) {
	addr := strings.TrimPrefix(s, ":")
	if _, err := strconv.Atoi(addr); err == nil {
		addr = "localhost:" + addr
	}
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	u, err := url.Parse(addr)
	port := 0
	if err == nil {
		port, _ = strconv.Atoi(u.Port())
	}
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Port() != "" && (port < 1 || port > 65535) {
		return "", fmt.Errorf("%q isn't a port or an address: give one like 3000 or http://localhost:3000/", s)
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

// previewClient asks a page whether it is there. It takes any certificate
// (a dev server signs its own) and any answer, a redirect included.
var previewClient = &http.Client{
	Timeout:       time.Minute, // a dev server can build its first page for a while
	Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// PreviewAnswers asks addr for its page and returns the status it answers
// with, 0 when nothing does.
func PreviewAnswers(ctx context.Context, addr string) int {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return 0
	}
	resp, err := previewClient.Do(req)
	if err != nil {
		return 0
	}
	_, _ = io.CopyN(io.Discard, resp.Body, 64<<10)
	resp.Body.Close()
	return resp.StatusCode
}

// Preview is a page that answers.
type Preview struct {
	URL    string
	Status int // what it answered with
}

// PreviewEnded is why a preview has no page: its job is over.
type PreviewEnded struct{ Job model.Job }

func (e *PreviewEnded) Error() string {
	why := e.Job.Reason
	if why == "" {
		why = fmt.Sprintf("exit %d", e.Job.ExitCode)
	}
	return fmt.Sprintf("%s ended before its page answered: %s (%s)", e.Job.ID, e.Job.State, why)
}

// ErrPreviewSilent is why a preview has no page: it runs, and nothing it
// started answers.
var ErrPreviewSilent = errors.New("its page didn't answer")

// previewEvery is how often AwaitPreview looks for the job's address.
var previewEvery = 500 * time.Millisecond

// AwaitPreview waits until the page of preview job id answers, at addr or,
// when that is "", wherever the job listens. It gives up with
// ErrPreviewSilent boot after the job started: time in the queue doesn't
// count.
func (c *Client) AwaitPreview(ctx context.Context, id, addr string, boot time.Duration) (Preview, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ended := make(chan model.Job, 1)
	go func() {
		if j, err := c.Wait(ctx, id); err == nil {
			ended <- j
		}
	}()
	answers := make(chan Preview)
	asking := map[string]bool{} // each address is asked once at a time, beside the others: one may never answer
	tick := time.NewTicker(previewEvery)
	defer tick.Stop()
	var started time.Time
	for {
		select {
		case <-ctx.Done():
			return Preview{}, ctx.Err()
		case j := <-ended:
			return Preview{}, &PreviewEnded{Job: j}
		case p := <-answers:
			if p.Status != 0 {
				return p, nil
			}
			delete(asking, p.URL)
			continue
		case <-tick.C:
		}
		if started.IsZero() {
			if !c.isRunning(ctx, id) {
				continue
			}
			started = time.Now()
		}
		if time.Since(started) > boot {
			return Preview{}, ErrPreviewSilent
		}
		at := []string{addr}
		if addr == "" {
			logs, _ := c.Logs(ctx, id)
			at = previewAddresses(logs, func() ([]listener, bool) { return jobListeners(id) })
		}
		for _, u := range at {
			if asking[u] {
				continue
			}
			asking[u] = true
			go func() {
				p := Preview{URL: u, Status: PreviewAnswers(ctx, u)}
				select {
				case answers <- p:
				case <-ctx.Done():
				}
			}()
		}
	}
}

func (c *Client) isRunning(ctx context.Context, id string) bool {
	st, err := c.Status(ctx)
	return err == nil && slices.ContainsFunc(st.Running, func(j model.Job) bool { return j.ID == id })
}

// listener is a TCP address a job listens on: the host to reach it by.
type listener struct {
	host string
	port int
}

var (
	ansiCodes = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")
	localURL  = regexp.MustCompile(`https?://(?:localhost|[\w.-]+\.localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1?\])(?::\d{1,5})?(?:/[^\s"'<>()\x60]*)?`)
)

// previewAddresses are where a job's page may be: the local addresses its
// log names, which have the path to open, then the others it listens on.
// Where Takt sees what the job listens on, only those count: a log also
// names the services a server talks to.
func previewAddresses(logs string, listening func() ([]listener, bool)) []string {
	ls, seen := listening()
	var out []string
	named := map[int]bool{}
	for _, m := range localURL.FindAllString(ansiCodes.ReplaceAllString(logs, ""), 50) {
		u, err := url.Parse(strings.TrimRight(m, ".,;:"))
		if err != nil {
			continue
		}
		port, _ := strconv.Atoi(u.Port())
		if port == 0 {
			port = map[string]int{"http": 80, "https": 443}[u.Scheme]
		}
		if named[port] || seen && !slices.ContainsFunc(ls, func(l listener) bool { return l.port == port }) {
			continue
		}
		named[port] = true
		if h := u.Hostname(); h == "0.0.0.0" || h == "::" { // every address: no browser opens that one
			u.Host = "localhost:" + strconv.Itoa(port)
		}
		if u.Path == "" {
			u.Path = "/"
		}
		out = append(out, u.String())
	}
	slices.SortFunc(ls, func(a, b listener) int { return a.port - b.port })
	for _, l := range ls {
		if !named[l.port] {
			named[l.port] = true
			out = append(out, fmt.Sprintf("http://%s:%d/", l.host, l.port))
		}
	}
	return out
}
