package registry

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"takt.now/takt/internal/link"
)

// Access is how a worker reaches the registry: the coordinator's addresses,
// its key pin and the worker's own link token.
type Access struct {
	URLs  []string `json:"urls"`
	Pin   string   `json:"pin"`
	Token string   `json:"token"`
}

// Proxy is a plain-HTTP registry on 127.0.0.1 that forwards to the
// coordinator over TLS trusted by its pinned key, adding the worker's token.
// Docker trusts loopback registries without TLS, so a worker needs no
// insecure-registries entry, no CA and no docker login.
type Proxy struct {
	// Addr is host:port for image references ("127.0.0.1:41234").
	Addr string
	srv  *http.Server
}

// ProbeTimeout bounds how long OpenProxy waits for the coordinator's
// addresses, all tried at once.
var ProbeTimeout = 5 * time.Second

// StallTimeout is how long a download may go without a byte from the
// coordinator before the proxy drops its connection. Docker then asks for
// the layer again on a new one, and gives up after a few tries, so a job
// builds its image itself rather than wait for as long as the link is dead.
var StallTimeout = 2 * time.Minute

// stallBody cancels its request when one Read waits longer than
// StallTimeout. Only the coordinator's silence counts, never the time the
// client takes to store what it got.
type stallBody struct {
	io.ReadCloser
	timer  *time.Timer
	cancel context.CancelFunc
}

func (b *stallBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func (b *stallBody) Read(p []byte) (int, error) {
	b.timer.Reset(StallTimeout)
	defer b.timer.Stop()
	return b.ReadCloser.Read(p)
}

// stallTransport applies StallTimeout to downloads. An upload's answer may
// rightly take long, while the coordinator checks and stores the layer.
type stallTransport struct{ http.RoundTripper }

func (t stallTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet {
		return t.RoundTripper.RoundTrip(r)
	}
	ctx, cancel := context.WithCancel(r.Context())
	timer := time.AfterFunc(StallTimeout, cancel)
	resp, err := t.RoundTripper.RoundTrip(r.WithContext(ctx))
	timer.Stop()
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &stallBody{ReadCloser: resp.Body, timer: timer, cancel: cancel}
	return resp, nil
}

// OpenProxy finds a coordinator address whose registry answers and listens
// on a free loopback port until Close or ctx ends.
func OpenProxy(ctx context.Context, acc Access) (*Proxy, error) {
	tr := link.PinnedTransport(acc.Pin)
	base, err := firstAnswering(ctx, tr, acc)
	if err != nil {
		tr.CloseIdleConnections()
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	rp := &httputil.ReverseProxy{
		Transport: stallTransport{tr},
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(base)
			r.Out.Host = base.Host
			r.Out.Header.Set("Authorization", "Bearer "+acc.Token)
		},
	}
	p := &Proxy{Addr: ln.Addr().String()}
	p.srv = &http.Server{
		ReadHeaderTimeout: 30 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/v2/") && r.URL.Path != "/v2" {
				http.NotFound(w, r)
				return
			}
			rp.ServeHTTP(w, r)
		}),
	}
	go func() { _ = p.srv.Serve(ln) }()
	go func() {
		<-ctx.Done()
		p.Close()
	}()
	return p, nil
}

// Close stops the proxy.
func (p *Proxy) Close() {
	if p != nil && p.srv != nil {
		_ = p.srv.Close()
	}
}

// firstAnswering asks every address in acc at once and returns the first
// whose registry answers. Tried one after another, a Linux
// VM on Windows waited 5 seconds for each address its firewall dropped
// before it built the image itself.
func firstAnswering(ctx context.Context, tr http.RoundTripper, acc Access) (*url.URL, error) {
	pctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	type answer struct {
		u   *url.URL
		err error
	}
	answers := make(chan answer, len(acc.URLs))
	n := 0
	for _, raw := range acc.URLs {
		pu, err := url.Parse(strings.TrimRight(raw, "/"))
		if err != nil {
			continue
		}
		n++
		go func() {
			req, _ := http.NewRequestWithContext(pctx, http.MethodGet, pu.String()+"/v2/", nil)
			req.Header.Set("Authorization", "Bearer "+acc.Token)
			resp, err := tr.RoundTrip(req)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					err = fmt.Errorf("%s answered %s", pu.Host, resp.Status)
				}
			}
			answers <- answer{pu, err}
		}()
	}
	if n == 0 {
		return nil, fmt.Errorf("no address to try")
	}
	var lastErr error
	for range n {
		a := <-answers
		if a.err == nil {
			return a.u, nil
		}
		lastErr = a.err
	}
	return nil, lastErr
}
