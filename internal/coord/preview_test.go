package coord

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/link"
	"takt.now/takt/internal/model"
)

// TestPreviewServer is no test: it is the server the previews below run,
// which says nothing about where it listens, as python3 -m http.server
// doesn't when its output goes to a file.
func TestPreviewServer(t *testing.T) {
	mode := os.Getenv("TAKT_TEST_PREVIEW")
	if mode == "" {
		t.Skip("run by the preview tests")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if mode == "log" {
		fmt.Printf("Listening on http://%s/\n", l.Addr())
	}
	go func() { time.Sleep(time.Minute); os.Exit(0) }() // never outlives a test that failed
	_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "hello") }))
}

// A preview starts on a machine with no room for a job, and its address is
// the one its own server answers at.
func TestAPreviewStartsOnABusyMachineAndSaysWhereItIs(t *testing.T) {
	hostJobs(t)
	c, cfg := remoteFleet(t)
	calls := testWorkerCalls(cfg.Name)
	probe := calls["probe"]
	calls["probe"] = link.Command(func(ctx context.Context, args []string, in io.Reader, out io.Writer) (any, error) {
		v, err := probe(ctx, args, in, out)
		if m, ok := v.(model.Machine); ok {
			m.CPUUsePct, m.CPUPSI, m.CPUPSIMeasured = 100, 90, true
			v = m
		}
		return v, err
	})
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cfg.URL = cfg.URLs[1]
	hello := link.Hello{Machine: cfg.Name, Version: model.BuildVersion, OS: runtime.GOOS, Arch: runtime.GOARCH}
	go func() { _ = link.Serve(ctx, cfg, hello, link.Handler(calls), func(string, ...any) {}) }()
	waitFor(t, "a busy machine", 20*time.Second, func() bool {
		m, ok, _ := c.store.GetMachine(cfg.Name)
		return ok && m.Online && m.CPUUsePct == 100
	})
	cl := NewRemoteClient(cfg)
	dir := t.TempDir()
	usual, err := cl.Submit(ctx, model.Job{Command: "true", Kind: "usual", Here: true, WorkDir: dir, Detached: true})
	if err != nil {
		t.Fatal(err)
	}
	server := "'" + os.Args[0] + "' -test.run '^TestPreviewServer$'"
	mode := "log"
	if runtime.GOOS == "linux" {
		mode = "silent" // found by what it listens on
	}
	job, err := cl.Submit(ctx, model.Job{Command: server, Kind: "preview", Here: true, Preview: true, WorkDir: dir, Detached: true, Env: []string{"TAKT_TEST_PREVIEW=" + mode, "TAKT_WORKER_BIN="}}) // as in a session of its own, which passes nothing on
	if err != nil {
		t.Fatal(err)
	}
	if job.TimeoutSec != PreviewTimeout {
		t.Errorf("it runs for %d s, want %d", job.TimeoutSec, PreviewTimeout)
	}
	page, err := cl.AwaitPreview(ctx, job.ID, "", time.Minute)
	if err != nil {
		logs, _ := cl.Logs(ctx, job.ID)
		t.Fatalf("no page: %v\n%s", err, logs)
	}
	if page.Status != http.StatusOK || !strings.HasPrefix(page.URL, "http://127.0.0.1:") || PreviewAnswers(ctx, page.URL) != http.StatusOK {
		t.Errorf("page %+v", page)
	}
	if j, _, _ := c.store.GetJob(usual.ID); j.State != model.StateQueued {
		t.Errorf("an ordinary job is %s on a machine without room", j.State)
	}
	if err := cl.Cancel(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the cancelled preview's server to stop", 20*time.Second, func() bool { return PreviewAnswers(ctx, page.URL) == 0 })
}

func TestAwaitPreviewGivesUp(t *testing.T) {
	c, cfg := remoteFleet(t)
	cl := NewRemoteClient(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	save := func(j model.Job) {
		t.Helper()
		if err := c.store.SaveJob(j); err != nil {
			t.Fatal(err)
		}
	}
	running := model.Job{ID: "20260101-000000-0000aaaa", State: model.StateRunning, Machine: "gpubox", Preview: true, Detached: true, StartedAt: time.Now()}
	save(running)
	if _, err := cl.AwaitPreview(ctx, running.ID, "", time.Millisecond); !errors.Is(err, ErrPreviewSilent) {
		t.Errorf("a server that listens nowhere: %v", err)
	}
	failed := running
	failed.ID, failed.State, failed.ExitCode, failed.Reason = "20260101-000000-0000bbbb", model.StateFailed, 98, "exit 98"
	save(failed)
	var ended *PreviewEnded
	if _, err := cl.AwaitPreview(ctx, failed.ID, "", time.Minute); !errors.As(err, &ended) || ended.Job.ExitCode != 98 {
		t.Errorf("a server that failed: %v", err)
	}
	// The address it was told, whatever its log and sockets say.
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if p, err := cl.AwaitPreview(ctx, running.ID, srv.URL+"/", time.Minute); err != nil || p.URL != srv.URL+"/" || p.Status != 404 {
		t.Errorf("at its own address: %+v %v", p, err)
	}
}

func TestOnlyAServerIsAPreview(t *testing.T) {
	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	// takt run quotes every word it is given.
	quoted := func(cmd string) string {
		if strings.ContainsAny(cmd, ";&|") {
			return cmd
		}
		return "'" + strings.Join(strings.Fields(cmd), "' '") + "'"
	}
	for _, cmd := range []string{
		"go test ./...", "bin/ci", "npm run build && npx serve dist", "cargo build --release", "make", "make -j8 all", "make test", "make dev test", "make serve && make test", "bundle exec rspec",
	} {
		for _, cmd := range []string{cmd, quoted(cmd)} {
			if _, err := c.Submit(model.Job{Command: cmd, Here: true, Preview: true}); err == nil || !strings.Contains(err.Error(), "looks like a test or a build") {
				t.Errorf("%q: %v", cmd, err)
			}
		}
	}
	for _, cmd := range []string{
		"python3 -m http.server 4040 -b 127.0.0.1 -d _site", "bin/dev", "bin/rails s -p 3001", "npm run dev", "npx vite", "make serve", "make -C site PORT=1 dev", "make dev PORT=3000", "cargo run --bin web",
	} {
		for _, cmd := range []string{cmd, quoted(cmd)} {
			if why := refusePreview(model.Job{Command: cmd, Here: true, Preview: true}); why != "" {
				t.Errorf("%q: %s", cmd, why)
			}
		}
	}
	if _, err := c.Submit(model.Job{Command: "bin/dev", Preview: true}); err == nil || !strings.Contains(err.Error(), "here") {
		t.Errorf("a preview for any machine: %v", err)
	}
}

func TestPreviewAddresses(t *testing.T) {
	unseen := func() ([]listener, bool) { return nil, false }
	listens := func(ls ...listener) func() ([]listener, bool) {
		return func() ([]listener, bool) { return ls, true }
	}
	for _, tc := range []struct {
		name, logs string
		listening  func() ([]listener, bool)
		want       []string
	}{
		{"nothing yet", "booting", unseen, nil},
		{"vite, in colour", "  Local:   \x1b[36mhttp://localhost:\x1b[1m5173\x1b[22m/app/\x1b[39m\n", unseen, []string{"http://localhost:5173/app/"}},
		{"every address", "Listening on http://0.0.0.0:3000.\n* Listening on http://[::]:3000", unseen, []string{"http://localhost:3000/"}},
		{"another machine's", "see https://example.com:8080/docs", unseen, nil},
		{"a silent server", "", listens(listener{"127.0.0.1", 4040}), []string{"http://127.0.0.1:4040/"}},
		{"a service it talks to", "search at http://localhost:9200\nup at http://localhost:3000/en", listens(listener{"localhost", 3000}), []string{"http://localhost:3000/en"}},
		{"two servers", "http://localhost:3036/vite", listens(listener{"localhost", 5000}, listener{"localhost", 3036}, listener{"localhost", 3000}), []string{"http://localhost:3036/vite", "http://localhost:3000/", "http://localhost:5000/"}},
	} {
		if got := previewAddresses(tc.logs, tc.listening); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	for in, want := range map[string]string{
		"3000": "http://localhost:3000/", ":3000": "http://localhost:3000/", "127.0.0.1:8080": "http://127.0.0.1:8080/",
		"https://app.localhost:3000/admin": "https://app.localhost:3000/admin", "http://localhost": "http://localhost/",
		"": "", "0": "", "70000": "", "ftp://localhost:21": "", "http://": "",
	} {
		if got, err := ParsePreviewAddress(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
}

func TestJobListenersAreTheJobsOwn(t *testing.T) {
	if runtime.GOOS != "linux" {
		if ls, ok := jobListeners("x"); ok || ls != nil {
			t.Fatalf("listeners %v", ls)
		}
		t.Skip("only Linux says what a job listens on")
	}
	const id = "20260101-000000-0000cccc"
	if _, ok := jobListeners(id); ok {
		t.Fatal("a job with no processes was found")
	}
	other, err := net.Listen("tcp", "127.0.0.1:0") // this process's, not the job's
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	cmd := exec.Command(filepath.Clean(os.Args[0]), "-test.run", "^TestPreviewServer$")
	cmd.Env = append(os.Environ(), "TAKT_TEST_PREVIEW=silent", "TAKT_JOB_ID="+id)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var got []listener
	waitFor(t, "the job's listener", 20*time.Second, func() bool {
		got, _ = jobListeners(id)
		return len(got) > 0
	})
	if len(got) != 1 || got[0].host != "127.0.0.1" || got[0].port == other.Addr().(*net.TCPAddr).Port {
		t.Fatalf("listeners %v", got)
	}
}
