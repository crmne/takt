package coord

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDashboardFirstRun: a fleet of one machine and no job opens with what
// to do next, three steps that tick themselves off: a first job, an agent's job, a second
// machine, a job from an agent. The panel goes once all three are done, or
// once hidden, and stays inside a phone's width. A new fleet has nothing
// that needs the person, so the needs-you line stays hidden.
//
// With TAKT_DASHBOARD_SHOTS set it also saves screenshots.
func TestDashboardFirstRun(t *testing.T) {
	chromeBin := chromium(t)
	// No coding agent here has Takt's skill: the second step says how to
	// teach them, never that a new session knows Takt.
	t.Setenv("HOME", t.TempDir())
	taught.Lock()
	taught.at = time.Time{}
	taught.Unlock()
	c, _ := oneMachineFleet(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/fr-check", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		src := fmt.Sprintf("/?theme=%s&view=%s&nosse=1", q.Get("theme"), q.Get("view"))
		html := fmt.Sprintf(`<!doctype html><html><body style="margin:0"><iframe id="f" src="%s" style="width:%spx;height:900px;border:0"></iframe><script>
const done = (res) => { const el = document.createElement('pre'); el.id = 'fr-result'; el.textContent = JSON.stringify(res); document.body.appendChild(el); };
document.getElementById('f').addEventListener('load', () => setTimeout(() => run().catch(e => done({ error: String(e && e.stack || e) })), 450));
async function run() {
  const fw = document.getElementById('f').contentWindow, fd = fw.document;
  try { fw.localStorage.removeItem('takt.firstRunHidden'); } catch (_) {}
  const shown = (el) => !!el && el.getClientRects().length > 0;
  const panel = () => fd.getElementById('first-run');
  const look = () => ({
    shown: shown(panel()),
    title: shown(panel()) ? panel().querySelector('.fr-title').textContent : '',
    steps: shown(panel()) ? [...panel().querySelectorAll('.fr-step')].map(s => (s.classList.contains('done') ? 'done: ' : 'todo: ') + s.querySelector('.fr-text').textContent.replace(/\s+/g, ' ').trim()) : [],
    wide: fd.documentElement.scrollWidth > fw.innerWidth,
  });
  const st = await (await fetch('/api/status')).json();
  const res = { start: look(), needsYou: shown(fd.getElementById('needs-you')), badge: fd.getElementById('live-txt').textContent };
  // Copy puts the command on the clipboard.
  let clip = '';
  Object.defineProperty(fw.navigator, 'clipboard', { configurable: true, value: { writeText: async (t) => { clip = t; } } });
  const copy = panel().querySelector('.fr-copy');
  if (copy) { copy.dispatchEvent(new fw.MouseEvent('click', { bubbles: true })); await new Promise(r => setTimeout(r, 30)); }
  res.copied = clip + ' | ' + (copy ? copy.textContent : 'missing');
  // Where an agent has Takt's skill, a new session of it knows Takt.
  fw.render(Object.assign({}, st, { agents_taught: true }));
  res.taught = look();
  // A job from a person: the first step ticks.
  const job = { id: 'j1', kind: 'hello', command: 'echo hello', requested_by: 'ann', state: 'done', priority: 2, needs: { cores: 1, mem_mb: 512 }, created_at: new Date().toISOString() };
  fw.render(Object.assign({}, st, { recent: [job] }));
  res.afterJob = look();
  // A job from an agent: done, though there is no second machine.
  fw.render(Object.assign({}, st, { recent: [Object.assign({}, job, { requested_by: 'Claude Code (w1:pBV)' })] }));
  res.afterAgent = look();
  // Hide puts it away for good.
  fw.render(st);
  res.again = look();
  fd.querySelector('.fr-hide').dispatchEvent(new fw.MouseEvent('click', { bubbles: true }));
  res.hidden = look();
  res.remembered = fw.localStorage.getItem('takt.firstRunHidden');
  fw.localStorage.removeItem('takt.firstRunHidden');
  done(res);
}
</script></body></html>`, src, q.Get("w"))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	})
	mux.Handle("/", c.WebHandler())
	ts := httptest.NewServer(mux)
	defer ts.Close()

	if dir := os.Getenv("TAKT_DASHBOARD_SHOTS"); dir != "" {
		for _, view := range []string{"full", "compact"} {
			for _, s := range []struct {
				name, theme string
				w, h        int
			}{{"desktop-light", "light", 1280, 900}, {"desktop-dark", "dark", 1280, 900}, {"phone-light", "light", 390, 1400}, {"phone-dark", "dark", 390, 1400}} {
				path := filepath.Join(dir, "firstrun-"+view+"-"+s.name+".png")
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				err := exec.CommandContext(ctx, chromeBin, "--headless=new", "--disable-gpu", "--hide-scrollbars",
					fmt.Sprintf("--window-size=%d,%d", s.w, s.h), "--virtual-time-budget=1500", "--screenshot="+path,
					fmt.Sprintf("%s/?theme=%s&view=%s&nosse=1", ts.URL, s.theme, view)).Run()
				cancel()
				if err != nil {
					t.Fatalf("screenshot %s: %v", path, err)
				}
				t.Logf("screenshot %s", path)
			}
		}
	}

	type look struct {
		Shown, Wide bool
		Title       string
		Steps       []string
	}
	type result struct {
		Error                                      string
		Start, Taught, AfterJob, AfterAgent, Again look
		Hidden                                     look
		NeedsYou                                   bool
		Badge, Copied, Remembered                  string
	}
	for _, view := range []string{"full", "compact"} {
		for _, width := range []int{360, 1280} {
			for _, theme := range []string{"light", "dark"} {
				at := fmt.Sprintf("%s view at %dpx (%s)", view, width, theme)
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				out, err := exec.CommandContext(ctx, chromeBin, "--headless=new", "--disable-gpu", "--window-size=1440,1000",
					"--virtual-time-budget=3000", "--dump-dom", fmt.Sprintf("%s/fr-check?w=%d&theme=%s&view=%s", ts.URL, width, theme, view)).Output()
				cancel()
				if err != nil {
					t.Fatalf("%s: chromium: %v", at, err)
				}
				dom := string(out)
				i := strings.Index(dom, `<pre id="fr-result">`)
				if i < 0 {
					t.Fatalf("%s: no result", at)
				}
				rest := dom[i+len(`<pre id="fr-result">`):]
				if j := strings.Index(rest, `</pre>`); j >= 0 {
					rest = rest[:j]
				}
				var r result
				if err := json.Unmarshal([]byte(strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">").Replace(rest)), &r); err != nil {
					t.Fatalf("%s: %v in %q", at, err, rest)
				}
				if r.Error != "" {
					t.Fatalf("%s: the harness failed: %s", at, r.Error)
				}
				check := func(ok bool, format string, args ...any) {
					t.Helper()
					if !ok {
						t.Errorf("%s: "+format, append([]any{at}, args...)...)
					}
				}
				wantStart := []string{
					"todo: Run a first job: takt run -- echo hello Copy",
					"todo: Teach your coding agents Takt: takt skill install, then start a new session.",
					"todo: If you have another computer, add it: takt join <host> from here, or run the installer there",
				}
				check(len(r.Taught.Steps) == 3 && r.Taught.Steps[1] == "todo: Start a new agent session. It already knows Takt.",
					"with an agent taught: %q", r.Taught.Steps)
				check(r.Start.Shown && r.Start.Title == "Your fleet is running on build-box." && strings.Join(r.Start.Steps, "\n") == strings.Join(wantStart, "\n"),
					"a new fleet's panel: shown %v, %q, steps:\n%s", r.Start.Shown, r.Start.Title, strings.Join(r.Start.Steps, "\n"))
				check(!r.Start.Wide, "the first-run panel reaches past the page's width")
				check(!r.NeedsYou, "a new fleet shows a needs-you line")
				check(r.Badge == "live", "the badge says %q once the status came", r.Badge)
				check(r.Copied == "takt run -- echo hello | Copied", "Copy: %q", r.Copied)
				check(len(r.AfterJob.Steps) == 3 && strings.HasPrefix(r.AfterJob.Steps[0], "done: ") && strings.HasPrefix(r.AfterJob.Steps[1], "todo: ") && strings.HasPrefix(r.AfterJob.Steps[2], "todo: "),
					"after a first job: %q", r.AfterJob.Steps)
				check(!r.AfterAgent.Shown, "the panel waits for a second machine")
				check(r.Again.Shown && !r.Hidden.Shown && r.Remembered == "1", "Hide: shown before %v, after %v, remembered %q", r.Again.Shown, r.Hidden.Shown, r.Remembered)
			}
		}
	}
}
