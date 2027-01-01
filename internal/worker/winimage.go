package worker

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// One KVM host builds the fleet's Windows image (winkeep.go hands out the
// lease), the way Omarchy's Windows VM gets Windows through dockur/windows
// (MIT): Windows 11 Pro, the ISO from Microsoft's own download servers
// through the API behind microsoft.com/software-download/windows11, and
// Windows installed unattended from an answer file (winunattend.go). The
// steps, each shown on the dashboard:
//
//  1. downloading: Windows 11 (about 7.7 GB), the virtio-win drivers
//     (Fedora's), Git for Windows and Win32-OpenSSH;
//  2. installing: Windows Setup in a VM, from the ISO and an answer disc,
//     until the first logon starts OpenSSH;
//  3. setting up: the rest over SSH (Git, the boot task that starts a
//     job's own Takt worker, no sleep or updates), then a clean shutdown;
//  4. checking: a clone boots and answers, as a job's VM would;
//  5. sharing: the disk, compressed, goes to the coordinator's registry,
//     where the other hosts pull it from.
//
// Windows stays unactivated: it runs indefinitely that way, which suits
// VMs that live for one job. A failed build is tried again quietly later.

var (
	// winDownloadPage is the page the download API expects as referrer;
	// winProductEdition is its Windows 11 edition, as dockur names it.
	winDownloadPage   = "https://www.microsoft.com/en-us/software-download/windows11"
	winProductEdition = "3321"
	// winFallbackISO is the ISO when the API gives no link (Microsoft
	// refuses automated requests from some addresses): the one
	// dockur/windows' catalog lists, with its checksum.
	winFallbackISO = struct{ URL, SHA256 string }{
		"https://software-static.download.prss.microsoft.com/dbazure/888969d5-f34g-4e03-ac9d-1f9786c66749/26200.6584.250915-1905.25h2_ge_release_svc_refresh_CLIENT_CONSUMER_x64FRE_en-us.iso",
		"d141f6030fed50f75e2b03e1eb2e53646c4b21e5386047cb860af5223f102a32",
	}
	winVirtioURL = "https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/stable-virtio/virtio-win.iso"

	winGitRelease     = "https://api.github.com/repos/git-for-windows/git/releases/latest"
	winGitAsset       = regexp.MustCompile(`^Git-[0-9.]+-64-bit\.exe$`)
	winGitFallback    = "https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2/Git-2.56.1.2-64-bit.exe"
	winOpenSSHRelease = "https://api.github.com/repos/PowerShell/Win32-OpenSSH/releases/latest"
	winOpenSSHAsset   = regexp.MustCompile(`^OpenSSH-Win64-v[0-9.]+\.msi$`)
	winOpenSSHFallbck = "https://github.com/PowerShell/Win32-OpenSSH/releases/download/10.4.0.0p1-Preview/OpenSSH-Win64-v10.4.0.0.msi"

	// A browser's user agent for Microsoft, whose servers answer scripts
	// differently; a plain one elsewhere, as fedorapeople.org puts browsers
	// through a bot check (Anubis) and hands them a web page instead.
	winBrowserAgent = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"
	winPlainAgent   = "takt"

	winOVTokenRe = regexp.MustCompile(`[?&]w=([A-Fa-f0-9]+)`)
	winOVTicksRe = regexp.MustCompile(`rticks="\+?([0-9]+)`)
)

var winHTTP = &http.Client{
	// fedorapeople.org redirects to plain http: stay on https.
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 10 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme == "http" && strings.HasSuffix(req.URL.Host, "fedorapeople.org") {
			req.URL.Scheme = "https"
		}
		return nil
	},
}

// userAgentFor picks the user agent a download host answers properly.
func userAgentFor(u string) string {
	if p, err := url.Parse(u); err == nil && (p.Host == "microsoft.com" || strings.HasSuffix(p.Host, ".microsoft.com")) {
		return winBrowserAgent
	}
	return winPlainAgent
}

func winRequest(ctx context.Context, method, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgentFor(u))
	return winHTTP.Do(req)
}

// resolveWindowsISO finds the ISO's URL: a fresh link from Microsoft's
// download API, else the catalogued ISO (whose checksum is known).
func resolveWindowsISO(ctx context.Context, log io.Writer) (u, sum string) {
	link, err := windowsDownloadLink(ctx)
	if err == nil {
		return link, ""
	}
	fmt.Fprintf(log, "takt: Microsoft's download API: %v; using the catalogued ISO\n", err)
	return winFallbackISO.URL, winFallbackISO.SHA256
}

// windowsDownloadLink asks Microsoft's software download API for the
// Windows 11 x64 ISO in US English, as the download page does (and as
// dockur's mido.sh does): register a session, answer the page's
// fingerprinting script, ask for the language's SKU, then for its link.
func windowsDownloadLink(ctx context.Context) (string, error) {
	session, err := newUUID()
	if err != nil {
		return "", err
	}
	get := func(u string, referer bool) (string, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", winBrowserAgent)
		if referer {
			req.Header.Set("Referer", winDownloadPage)
		}
		resp, err := winHTTP.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode >= 400 {
			return "", fmt.Errorf("%s: %s", resp.Request.URL.Host, resp.Status)
		}
		return string(body), nil
	}
	const instance = "560dc9f3-1aa5-4a2f-b63c-9e18f8d0e175"
	if _, err := get("https://vlscppe.microsoft.com/tags?org_id=y6jn8c31&session_id="+session, false); err != nil {
		return "", err
	}
	ov, err := get("https://ov-df.microsoft.com/mdt.js?instanceId="+instance+"&PageId=si&session_id="+session, false)
	if err != nil {
		return "", err
	}
	w, ticks := winOVTokenRe.FindStringSubmatch(ov), winOVTicksRe.FindStringSubmatch(ov)
	if w == nil || ticks == nil {
		return "", errors.New("no session data from ov-df.microsoft.com")
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := get(fmt.Sprintf("https://ov-df.microsoft.com/?session_id=%s&CustomerId=%s&PageId=si&w=%s&mdt=%d&rticks=%s", session, instance, w[1], time.Now().UnixMilli(), ticks[1]), false); err != nil {
		return "", err
	}
	api := "https://www.microsoft.com/software-download-connector/api/"
	skus, err := get(api+"getskuinformationbyproductedition?profile=606624d44113&ProductEditionId="+winProductEdition+"&SKU=undefined&friendlyFileName=undefined&Locale=en-US&sessionID="+session, true)
	if err != nil {
		return "", err
	}
	sku, err := englishSKU(skus)
	if err != nil {
		return "", err
	}
	links, err := get(api+"GetProductDownloadLinksBySku?profile=606624d44113&ProductEditionId=undefined&SKU="+sku+"&friendlyFileName=undefined&Locale=en-US&sessionID="+session, true)
	if err != nil {
		return "", err
	}
	return x64Link(links)
}

// englishSKU picks US English from the API's SKUs.
func englishSKU(body string) (string, error) {
	var r struct {
		Skus []struct {
			ID       string `json:"Id"`
			Language string `json:"Language"`
		} `json:"Skus"`
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return "", fmt.Errorf("the SKU list isn't JSON: %s", firstLine(body))
	}
	for _, s := range r.Skus {
		if s.Language == "English" || s.Language == "English (United States)" {
			return s.ID, nil
		}
	}
	return "", errors.New("no US English SKU")
}

// x64Link picks the x64 ISO from the API's download options (type 1).
func x64Link(body string) (string, error) {
	if strings.Contains(body, "Sentinel marked this request as rejected") || strings.Contains(body, "unable to complete your request") {
		return "", errors.New("Microsoft refused the automated download from this address")
	}
	var r struct {
		Options []struct {
			URI  string `json:"Uri"`
			Type int    `json:"DownloadType"`
		} `json:"ProductDownloadOptions"`
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return "", fmt.Errorf("the download links aren't JSON: %s", firstLine(body))
	}
	for _, o := range r.Options {
		if o.Type == 1 && strings.HasPrefix(o.URI, "https://") && strings.Contains(o.URI, "x64") {
			return o.URI, nil
		}
	}
	return "", errors.New("no x64 ISO among the download links")
}

func newUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

// latestAsset is the download URL of the newest release's asset matching
// re, or fallback when GitHub doesn't say.
func latestAsset(ctx context.Context, api string, re *regexp.Regexp, fallback string) string {
	resp, err := winRequest(ctx, "GET", api)
	if err != nil {
		return fallback
	}
	defer resp.Body.Close()
	var rel struct {
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&rel) != nil {
		return fallback
	}
	for _, a := range rel.Assets {
		if re.MatchString(a.Name) && strings.HasPrefix(a.URL, "https://github.com/") {
			return a.URL
		}
	}
	return fallback
}

// download fetches u to dst, resuming dst.part, and reports progress. A
// finished dst is kept and not fetched again.
func download(ctx context.Context, u, dst string, progress func(done, total int64)) error {
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	part := dst + ".part"
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgentFor(u))
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := winHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch resp.StatusCode {
	case http.StatusPartialContent:
		flags |= os.O_APPEND
	case http.StatusOK:
		have = 0
		flags |= os.O_TRUNC
	case http.StatusRequestedRangeNotSatisfiable:
		return os.Rename(part, dst) // it was all there
	default:
		return fmt.Errorf("%s: %s", u, resp.Status)
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		return fmt.Errorf("%s: got a web page, not the file (a bot check or an error page)", u)
	}
	total := int64(-1)
	if resp.ContentLength >= 0 {
		total = have + resp.ContentLength
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	done := have
	last := time.Time{}
	buf := make([]byte, 1<<20)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
			done += int64(n)
			if progress != nil && time.Since(last) > 2*time.Second {
				progress(done, total)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if total >= 0 && done != total {
		return fmt.Errorf("%s: got %d of %d bytes", u, done, total)
	}
	if progress != nil {
		progress(done, total)
	}
	return os.Rename(part, dst)
}

func sha256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func randomPassword() string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	b := make([]byte, 24)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		b[i] = chars[n.Int64()]
	}
	return string(b)
}

// winBuilder is one image build: its state goes to dir/build.json for the
// dashboard, its log to log.
type winBuilder struct {
	dir      string
	log      io.Writer
	lease    bool // report progress to the coordinator: this host holds the build lease
	mu       sync.Mutex
	state    winBuildState
	reported time.Time
}

func (b *winBuilder) set(f func(*winBuildState)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	phase := b.state.Phase
	f(&b.state)
	writeWinBuildState(b.dir, b.state)
	// The other hosts wait on this build and show how far it is.
	if b.lease && (phase != b.state.Phase || time.Since(b.reported) > 30*time.Second) {
		b.reported = time.Now()
		detail, pct := b.state.progress()
		go func() { _, _ = askLease("progress", detail, pct, 0) }()
	}
}

func (b *winBuilder) say(format string, a ...any) {
	fmt.Fprintf(b.log, time.Now().Format("15:04:05")+" takt: "+format+"\n", a...)
}

// lockImageDir takes dir/build.lock, which a build or a pull holds.
func lockImageDir(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "build.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if !tryLockFile(lock) {
		lock.Close()
		return nil, errWinBuildRunning
	}
	// Who holds it, so turning Windows VMs off stops this process by its own PID.
	_ = lock.Truncate(0)
	_, _ = lock.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	return func() { lock.Close() }, nil
}

// winRetryDelay is how long after its nth failure in a row a host tries
// to get the image again: 10 minutes, 30 minutes, 2 hours, then every 6.
func winRetryDelay(n int) time.Duration {
	switch {
	case n <= 1:
		return 10 * time.Minute
	case n == 2:
		return 30 * time.Minute
	case n == 3:
		return 2 * time.Hour
	}
	return 6 * time.Hour
}

// failed records a failed build or pull for a quiet retry later, frees the
// lease, and tells the coordinator once.
func (b *winBuilder) failed(what string, err error, before winBuildState) {
	n := before.Failures + 1
	next := time.Now().Add(winRetryDelay(n))
	reason := firstLine(err.Error())
	b.say("%s failed: %v; trying again at %s", what, err, next.Local().Format("15:04"))
	b.lease = false
	b.set(func(s *winBuildState) {
		*s = winBuildState{Error: reason, FailedAt: time.Now(), Failures: n, NextTry: next}
	})
	_, _ = askLease("failed", reason, 0, 0)
	if ReportEvent != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = ReportEvent(ctx, "image", fmt.Sprintf("%s failed: %s; Takt tries again at %s", what, reason, next.Local().Format("15:04")))
	}
}

// BuildWindowsImage builds a Windows image in dir, makes it current, and
// shares it through the coordinator's registry. One build or pull runs at
// a time (dir/build.lock).
func BuildWindowsImage(ctx context.Context, dir string, log io.Writer) error {
	unlock, err := lockImageDir(dir)
	if err != nil {
		return err
	}
	defer unlock()
	before := readWinBuildState(dir)
	b := &winBuilder{dir: dir, log: log, lease: true}
	start := time.Now()
	if err := b.build(ctx); err != nil {
		b.failed("the Windows image build", err, before)
		return err
	}
	_, _ = askLease("ready", "", 0, 0)
	b.say("the image is ready after %s", time.Since(start).Round(time.Second))
	b.set(func(s *winBuildState) { *s = winBuildState{} })
	return nil
}

// PullWindowsImageInto fetches the fleet's image into dir (see winkeep.go).
func PullWindowsImageInto(ctx context.Context, dir, tag string, log io.Writer) error {
	unlock, err := lockImageDir(dir)
	if err != nil {
		return err
	}
	defer unlock()
	before := readWinBuildState(dir)
	b := &winBuilder{dir: dir, log: log}
	start := time.Now()
	if err := PullWindowsImage(ctx, dir, tag, b.say, b.set); err != nil {
		b.failed("downloading the Windows image", err, before)
		return err
	}
	_, _ = askLease("ready", "", 0, 0)
	b.say("the image is ready after %s", time.Since(start).Round(time.Second))
	b.set(func(s *winBuildState) { *s = winBuildState{} })
	return nil
}

func (b *winBuilder) build(ctx context.Context) error {
	if err := winBuildProblem(); err != nil {
		return err
	}
	code, varsTemplate, _ := findOVMF()
	b.destroyLeftovers()

	// 1. Downloads.
	dl := filepath.Join(b.dir, "downloads")
	if err := os.MkdirAll(dl, 0o755); err != nil {
		return err
	}
	fetch := func(what, u, dst string) error {
		b.say("downloading %s from %s", what, u)
		b.set(func(s *winBuildState) { *s = winBuildState{Phase: "downloading", What: what} })
		return download(ctx, u, dst, func(done, total int64) {
			b.set(func(s *winBuildState) { s.Done, s.Total = done, total })
		})
	}
	b.set(func(s *winBuildState) { *s = winBuildState{Phase: "downloading", What: "Windows"} })
	if st, err := os.Stat(filepath.Join(dl, "virtio-win.iso")); err == nil && st.Size() < 100<<20 {
		_ = os.Remove(filepath.Join(dl, "virtio-win.iso")) // a web page an older build kept
	}
	isoURL, isoSum := resolveWindowsISO(ctx, b.log)
	isoName := path.Base(mustURLPath(isoURL))
	iso := filepath.Join(dl, isoName)
	if err := fetch("Windows", isoURL, iso); err != nil {
		return fmt.Errorf("download Windows: %w", err)
	}
	if isoSum != "" {
		if got, err := sha256File(iso); err != nil || got != isoSum {
			_ = os.Remove(iso)
			return fmt.Errorf("the Windows ISO's checksum is %s, not %s", got, isoSum)
		}
	}
	pruneDownloads(dl, isoName)
	virtio := filepath.Join(dl, "virtio-win.iso")
	if err := fetch("virtio drivers", winVirtioURL, virtio); err != nil {
		return fmt.Errorf("download the virtio drivers: %w", err)
	}
	gitURL := latestAsset(ctx, winGitRelease, winGitAsset, winGitFallback)
	gitExe := filepath.Join(dl, path.Base(gitURL))
	if err := fetch("Git for Windows", gitURL, gitExe); err != nil {
		return fmt.Errorf("download Git for Windows: %w", err)
	}
	sshURL := latestAsset(ctx, winOpenSSHRelease, winOpenSSHAsset, winOpenSSHFallbck)
	sshMSI := filepath.Join(dl, path.Base(sshURL))
	if err := fetch("OpenSSH", sshURL, sshMSI); err != nil {
		return fmt.Errorf("download OpenSSH: %w", err)
	}

	// 2. Install.
	stamp := time.Now().Format("20060102-150405")
	vdir := filepath.Join(b.dir, "images", stamp)
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(vdir)
		}
	}()
	img := winImage{Format: winImageFormat, ISO: isoName, Code: code, Dir: vdir}
	pub, err := newWinKey(img.key())
	if err != nil {
		return err
	}
	password := randomPassword()
	if err := os.WriteFile(filepath.Join(vdir, "password"), []byte(password+"\n"), 0o600); err != nil {
		return err
	}
	answer := filepath.Join(vdir, "answer.iso")
	if err := writeAnswerDisc(answer, password, pub, gitExe, sshMSI); err != nil {
		return fmt.Errorf("answer disc: %w", err)
	}
	defer os.Remove(answer)

	var cl *ssh.Client
	var hostKey ssh.PublicKey
	name := winBuildPrefix + stamp
	cores := min(4, runtime.NumCPU())
	for try := 1; ; try++ {
		cl, hostKey, err = b.install(ctx, img, varsTemplate, name, cores, []string{iso, virtio, answer})
		if err == nil {
			break
		}
		if try == 3 || ctx.Err() != nil || !errors.Is(err, errSetupDidntStart) {
			return err
		}
		b.say("%v; starting over (try %d of 3)", err, try+1)
	}
	defer func() {
		cl.Close()
		dctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = winHV.Destroy(dctx, name)
	}()

	// 3. Set up over SSH, then shut down cleanly.
	b.say("Windows is up; setting it up over SSH")
	b.set(func(s *winBuildState) { *s = winBuildState{Phase: "setting up"} })
	for _, step := range winSetupSteps(password) {
		b.say("%s", step.What)
		code, err := winRun(ctx, cl, step.Command, nil, b.log)
		if err != nil {
			return fmt.Errorf("set up Windows: %s: %w", step.What, err)
		}
		if code != 0 && step.Fatal {
			return fmt.Errorf("set up Windows: %s: exit %d (see %s)", step.What, code, filepath.Join(b.dir, "build.log"))
		}
		if code != 0 {
			b.say("%s didn't work (exit %d); going on without it", step.What, code)
		}
	}
	img.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey)))
	_, _ = winRunOutput(ctx, cl, `rmdir /s /q C:\takt\setup`, nil)
	_, _ = winRunOutput(ctx, cl, `shutdown /s /t 3`, nil)
	cl.Close()
	if err := waitDomainGone(ctx, name, 10*time.Minute); err != nil {
		return fmt.Errorf("Windows didn't shut down: %w", err)
	}
	_ = os.Remove(answer)

	// 4. A clone boots and answers, as a job's would.
	b.set(func(s *winBuildState) { *s = winBuildState{Phase: "checking"} })
	img.BuiltAt = time.Now()
	if err := checkWinImage(ctx, b.dir, stamp, &img, b.say); err != nil {
		return err
	}
	if err := makeCurrent(b.dir, stamp, img); err != nil {
		return err
	}
	ok = true

	// 5. Share it, so the other hosts pull it instead of building it.
	b.share(ctx, img)
	return nil
}

// checkWinImage boots a clone of img as a job's VM would be and checks it
// answers, has Git and bash, and has the boot task for a job's worker.
func checkWinImage(ctx context.Context, dir, stamp string, img *winImage, say func(string, ...any)) error {
	say("starting a test VM from the new image")
	t0 := time.Now()
	vm, err := startWinVM(ctx, *img, winCheckPrefix+stamp, filepath.Join(dir, "check-"+stamp), 2, 4096, nil)
	if err != nil {
		return fmt.Errorf("test VM: %w", err)
	}
	defer vm.stop()
	tc, err := waitWinSSH(ctx, vm.port, img.key(), img.HostKey, 5*time.Minute, nil)
	if err != nil {
		// QEMU's own last words (a Windows host's VMs log there) say more
		// than the SSH timeout does.
		if raw, rerr := os.ReadFile(filepath.Join(vm.dir, "qemu.log")); rerr == nil && len(strings.TrimSpace(string(raw))) > 0 {
			say("QEMU said:\n%s", strings.TrimSpace(lastLines(string(raw), 5)))
			return fmt.Errorf("the test VM didn't answer over SSH (QEMU: %s): %w", firstLine(lastLines(string(raw), 1)), err)
		}
		return fmt.Errorf("the test VM didn't answer over SSH: %w", err)
	}
	defer tc.Close()
	img.BootSec = time.Since(t0).Seconds()
	out, err := winRunOutput(ctx, tc, `ver && git --version && where bash && schtasks /Query /TN TaktWorker >nul && echo boot task: ok`, nil)
	if err != nil {
		return fmt.Errorf("the test VM: %w", err)
	}
	say("the test VM answered after %.0fs:\n%s", img.BootSec, strings.TrimSpace(out))
	img.Windows = windowsVersion(out)
	return nil
}

// makeCurrent writes img's image.json and points dir/current at it.
func makeCurrent(dir, stamp string, img winImage) error {
	raw, _ := json.MarshalIndent(img, "", "  ")
	if err := os.WriteFile(filepath.Join(img.Dir, "image.json"), raw, 0o644); err != nil {
		return err
	}
	if err := pointCurrent(dir, stamp); err != nil {
		return err
	}
	return nil
}

// share compresses the image's disk and pushes the image to the
// coordinator's registry, when the coordinator can hold it. Without that,
// the other hosts build their own; this host keeps its image either way.
func (b *winBuilder) share(ctx context.Context, img winImage) bool {
	reply, err := askLease("share", "", 0, allocatedBytes(img.disk()))
	if err != nil {
		if !errors.Is(err, ErrNoLease) {
			b.say("not sharing the image: %v", err)
		}
		return false
	}
	if !reply.Share {
		b.say("the coordinator can't hold the image (%s); the other hosts build their own", reply.Why)
		return false
	}
	acc := winImageRegistry(reply)
	if acc == nil {
		b.say("not sharing the image: no way to reach the coordinator's registry")
		_, _ = askLease("failed", "no registry", 0, 0)
		return false
	}
	shareDir := filepath.Join(img.Dir, "share")
	_ = os.MkdirAll(shareDir, 0o755)
	defer os.RemoveAll(shareDir)
	b.set(func(s *winBuildState) { *s = winBuildState{Phase: "sharing"} })
	b.say("compressing the disk to share it")
	t0 := time.Now()
	if out, err := qemuImgCmd(ctx, "convert", "-c", "-m", "8", "-W", "-O", "qcow2", "-o", "compression_type=zstd", img.disk(), filepath.Join(shareDir, "disk.qcow2")).CombinedOutput(); err != nil {
		b.say("not sharing the image: qemu-img: %v: %s", err, strings.TrimSpace(string(out)))
		_, _ = askLease("failed", "compress", 0, 0)
		return false
	}
	b.say("compressed to %s in %s; pushing it to the coordinator", humanBytes(fileSize(filepath.Join(shareDir, "disk.qcow2"))), time.Since(t0).Round(time.Second))
	addr, closeProxy, err := openRegistry(ctx, *acc)
	if err != nil {
		b.say("not sharing the image: %v", err)
		_, _ = askLease("failed", "registry", 0, 0)
		return false
	}
	defer closeProxy()
	t0 = time.Now()
	tag := WinImageTag(winImageFormat, runtime.GOARCH)
	if err := pushWindowsImage(ctx, "http://"+addr, img, shareDir, tag, func(done, total int64) {
		b.set(func(s *winBuildState) { s.Done, s.Total = done, total })
	}); err != nil {
		b.say("not sharing the image: %v", err)
		_, _ = askLease("failed", "push", 0, 0)
		return false
	}
	b.say("shared as %s:%s in %s", WinImageRepo, tag, time.Since(t0).Round(time.Second))
	_, _ = askLease("done", tag, 0, 0)
	return true
}

// winBootKeyPresses is how many seconds of the install disc's boot prompt
// get a key press.
const winBootKeyPresses = 10

var errSetupDidntStart = errors.New("Windows Setup didn't start writing to the disk")

// install runs Windows Setup in a VM until the first logon has OpenSSH up,
// and returns a connection to it.
func (b *winBuilder) install(ctx context.Context, img winImage, varsTemplate, name string, cores int, cdroms []string) (*ssh.Client, ssh.PublicKey, error) {
	b.set(func(s *winBuildState) { *s = winBuildState{Phase: "installing"} })
	_ = winHV.Destroy(context.Background(), name)
	_ = os.Remove(img.disk())
	if out, err := qemuImgCmd(ctx, "create", "-q", "-f", "qcow2", img.disk(), "128G").CombinedOutput(); err != nil {
		return nil, nil, fmt.Errorf("qemu-img: %v: %s", err, out)
	}
	if err := copyVMFile(varsTemplate, img.vars()); err != nil {
		return nil, nil, err
	}
	port, err := freeLocalPort()
	if err != nil {
		return nil, nil, err
	}
	d := winDomain{Name: name, Cores: cores, MemMB: 4096, Disk: img.disk(), Code: img.Code, Vars: img.vars(), CDROMs: cdroms, SSHPort: port}
	b.say("starting Windows Setup in %s (%d cores, 4 GB)", name, cores)
	if err := winHV.Start(ctx, d, img.Dir); err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*ssh.Client, ssh.PublicKey, error) {
		dctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = winHV.Destroy(dctx, name)
		return nil, nil, err
	}
	// The disc's boot loader asks for a key ("Press any key to boot from
	// CD or DVD") and boots the disk instead when none comes, so press
	// one for it while it asks: it does within a few seconds of starting.
	// Not longer: by 20 seconds Setup's window is up, and a space there
	// presses its Cancel button. A missed prompt leaves the disk empty,
	// which install catches and starts over.
	for i := 0; i < winBootKeyPresses && ctx.Err() == nil; i++ {
		_ = winHV.SendKey(ctx, name, "KEY_SPACE")
		time.Sleep(time.Second)
	}
	var mu sync.Mutex
	var hostKey ssh.PublicKey
	sshCtx, stopSSH := context.WithCancel(ctx)
	defer stopSSH()
	type conn struct {
		cl  *ssh.Client
		err error
	}
	got := make(chan conn, 1)
	go func() {
		cl, err := waitWinSSH(sshCtx, port, img.key(), "", 2*time.Hour, func(k ssh.PublicKey) {
			mu.Lock()
			hostKey = k
			mu.Unlock()
		})
		got <- conn{cl, err}
	}()
	started := time.Now()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case c := <-got:
			if c.err != nil {
				return fail(fmt.Errorf("Windows didn't answer over SSH: %w", c.err))
			}
			mu.Lock()
			defer mu.Unlock()
			return c.cl, hostKey, nil
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-tick.C:
			written := allocatedBytes(img.disk())
			b.set(func(s *winBuildState) { s.Done = written })
			if time.Since(started) > 5*time.Minute && written < 512<<20 {
				return fail(errSetupDidntStart)
			}
			sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			running, err := winHV.List(sctx)
			cancel()
			if err != nil || !slices.Contains(running, name) {
				return fail(fmt.Errorf("the VM stopped during Windows Setup; %s", winHV.LogHint(name)))
			}
		}
	}
}

// waitDomainGone waits for a transient domain to shut off (and so vanish).
func waitDomainGone(ctx context.Context, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		running, err := winHV.List(sctx)
		cancel()
		if err == nil && !slices.Contains(running, name) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return errors.New("still running after " + timeout.String())
}

// destroyLeftovers stops a build's or test boot's VM an interrupted build left.
func (b *winBuilder) destroyLeftovers() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	running, err := winHV.List(ctx)
	if err != nil {
		return
	}
	for _, n := range running {
		if strings.HasPrefix(n, winBuildPrefix) || strings.HasPrefix(n, winCheckPrefix) {
			b.say("stopping %s, left by an earlier build", n)
			_ = winHV.Destroy(ctx, n)
		}
	}
	entries, _ := os.ReadDir(b.dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "check-") {
			_ = os.RemoveAll(filepath.Join(b.dir, e.Name()))
		}
	}
	cur := currentWindowsImage(b.dir)
	imgs, _ := os.ReadDir(filepath.Join(b.dir, "images"))
	for _, e := range imgs {
		p := filepath.Join(b.dir, "images", e.Name())
		if !fileExists(filepath.Join(p, "image.json")) && (cur == nil || !sameImageDir(p, cur.Dir)) {
			_ = os.RemoveAll(p) // a build that never finished
		}
	}
}

// pruneDownloads deletes Windows ISOs other than keep: an older build's.
func pruneDownloads(dl, keep string) {
	entries, _ := os.ReadDir(dl)
	for _, e := range entries {
		n := e.Name()
		if strings.HasSuffix(strings.ToLower(strings.TrimSuffix(n, ".part")), ".iso") && n != keep && n != keep+".part" && !strings.HasPrefix(n, "virtio-win") {
			_ = os.Remove(filepath.Join(dl, n))
		}
	}
}

func mustURLPath(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Path
	}
	return u
}

// writeAnswerDisc writes the disc Windows Setup reads its answers from.
func writeAnswerDisc(dst, password, pubKey, gitExe, sshMSI string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	err = writeISO(f, "TAKT", []isoFile{
		{Name: "AUTOUNATTEND.XML", Data: []byte(winAnswerFile(password))},
		{Name: "TAKTSETUP.PS1", Data: []byte(winFirstLogonScript)},
		{Name: "TAKT.PUB", Data: []byte(pubKey + "\n")},
		{Name: "TAKTBOOT.CMD", Data: []byte(winBootScript)},
		{Name: "GIT.EXE", Path: gitExe},
		{Name: "OPENSSH.MSI", Path: sshMSI},
	}, time.Now())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// runWindowsImageCLI is `takt worker windows-image <build|pull TAG|status>`.
func runWindowsImageCLI(args []string) int {
	dir := windowsImageDir()
	if len(args) == 0 {
		args = []string{"status"}
	}
	logTo := func() (io.Writer, func(), error) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, nil, err
		}
		f, err := os.OpenFile(filepath.Join(dir, "build.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return nil, nil, err
		}
		return io.MultiWriter(f, os.Stderr), func() { f.Close() }, nil
	}
	switch {
	case args[0] == "build" || args[0] == "pull" && len(args) == 2:
		w, done, err := logTo()
		if err != nil {
			fmt.Fprintln(os.Stderr, "takt worker windows-image:", err)
			return 1
		}
		defer done()
		if args[0] == "build" {
			err = BuildWindowsImage(context.Background(), dir, w)
		} else {
			err = PullWindowsImageInto(context.Background(), dir, args[1], w)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "takt worker windows-image:", err)
			return 1
		}
		return 0
	case args[0] == "share":
		// Push the current image to the coordinator again (its registry was
		// wiped, or the image was built without one).
		cur := currentWindowsImage(dir)
		if cur == nil {
			fmt.Fprintln(os.Stderr, "takt worker windows-image share: no image here")
			return 1
		}
		unlock, err := lockImageDir(dir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "takt worker windows-image share:", err)
			return 1
		}
		defer unlock()
		w, done, err := logTo()
		if err != nil {
			fmt.Fprintln(os.Stderr, "takt worker windows-image share:", err)
			return 1
		}
		defer done()
		b := &winBuilder{dir: dir, log: w}
		if !b.share(context.Background(), *cur) {
			return 1
		}
		b.set(func(s *winBuildState) { *s = winBuildState{} })
		return 0
	case args[0] == "share-project" && len(args) == 2:
		// Push a project's image to the coordinator, which the job that
		// built it starts in the background.
		w, done, err := logTo()
		if err != nil {
			fmt.Fprintln(os.Stderr, "takt worker windows-image share-project:", err)
			return 1
		}
		defer done()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		if err := shareWinProjectImage(ctx, dir, args[1], w); err != nil {
			fmt.Fprintf(w, "takt: not sharing the Windows project image %s: %v\n", args[1], err)
			return 1
		}
		return 0
	case args[0] == "retry":
		if err := RetryWindowsImage(); err != nil {
			fmt.Fprintln(os.Stderr, "takt worker windows-image retry:", err)
			return 1
		}
		return 0
	case args[0] == "status":
		fmt.Println("image dir:", dir)
		if item, bad := hostWindowsVMProblem(); bad {
			fmt.Printf("%s: %s (fix: %s)\n", item.What, item.Detail, item.Fix)
		}
		cur := currentWindowsImage(dir)
		if cur != nil {
			fmt.Printf("current: %s, built %s, %s, boots in %.0fs\n", cur.Dir, cur.BuiltAt.Local().Format("2 Jan 2006 15:04"), cur.Windows, cur.BootSec)
		}
		st := readWinBuildState(dir)
		plan := planWindowsImage(time.Now(), cur, st, winBuildRunning(dir), readKeeperNote(dir))
		if plan.Note != nil {
			fmt.Printf("%s: %s\n", plan.Note.What, plan.Note.Detail)
		}
		if st.Error != "" {
			fmt.Printf("last failure: %s; next try %s\n", st.Error, st.NextTry.Local().Format("2 Jan 15:04"))
		}
		return 0
	}
	fmt.Fprintln(os.Stderr, "usage: takt worker windows-image <build|pull TAG|share|share-project KEY|retry|status>")
	return 2
}
