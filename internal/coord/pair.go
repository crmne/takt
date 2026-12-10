package coord

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"takt.now/takt/internal/discover"
	"takt.now/takt/internal/link"
	"takt.now/takt/internal/model"
)

// Pairing is how the installer's wizard joins a machine without a join
// line: the machine asks to join over the coordinator's link port, shows a
// short code, and waits; someone approves the request with the same code
// on the coordinator's dashboard or with takt approve, and only then does
// the machine get a token. Nobody on the network joins without that.
// The code is derived from the coordinator's key and the request, so the
// machine's code and the dashboard's match only when the machine reached
// this coordinator, not one pretending to be it.

// PairWait is how long a request waits for approval.
var PairWait = 15 * time.Minute

// maxPending bounds the requests waiting at once, against a flood.
const maxPending = 16

// PairRequest is a machine asking to join, and what it asked for.
type PairRequest struct {
	ID          string    `json:"id"`
	Code        string    `json:"code"`
	Machine     string    `json:"machine"`
	OS          string    `json:"os,omitempty"`
	Arch        string    `json:"arch,omitempty"`
	From        string    `json:"from,omitempty"` // the address it asked from
	RunJobs     bool      `json:"run_jobs"`
	AutoSleep   bool      `json:"auto_sleep,omitempty"`
	Interactive *bool     `json:"interactive,omitempty"`
	At          time.Time `json:"at"`
	State       string    `json:"state"` // pending, approved, denied
	token       string    // minted on approval, handed over once
}

type pairings struct {
	mu   sync.Mutex
	reqs map[string]*PairRequest
}

func (p *pairings) init() {
	if p.reqs == nil {
		p.reqs = map[string]*PairRequest{}
	}
}

// expire drops requests past PairWait; caller holds mu.
func (p *pairings) expire(now time.Time) {
	for id, r := range p.reqs {
		if now.Sub(r.At) > PairWait {
			delete(p.reqs, id)
		}
	}
}

// pairCode is the code both ends show: from the coordinator's key pin and
// the request's id, six characters in two groups.
func pairCode(pin, id string) string {
	sum := sha256.Sum256([]byte("takt-pair\x00" + pin + "\x00" + id))
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no 0/O, 1/I
	var b strings.Builder
	for i := 0; i < 6; i++ {
		if i == 3 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[int(sum[i])%len(alphabet)])
	}
	return b.String()
}

// PairCode is pairCode, for the wizard, which computes it from the key it
// pinned.
func PairCode(pin, id string) string { return pairCode(pin, id) }

// askPair records a request to join.
func (c *Coordinator) askPair(r PairRequest, from string) (PairRequest, error) {
	if !machineName.MatchString(r.Machine) || r.Machine == legacyLocal {
		return PairRequest{}, fmt.Errorf("%q isn't a machine name Takt takes (lowercase letters, digits and -)", r.Machine)
	}
	if _, ok, _ := c.store.GetMachine(r.Machine); ok {
		return PairRequest{}, fmt.Errorf("a machine called %s is in the fleet already: choose another name", r.Machine)
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return PairRequest{}, err
	}
	r.ID = hex.EncodeToString(b)
	r.Code = pairCode(c.linkPin, r.ID)
	r.From, r.At, r.State, r.token = from, time.Now(), "pending", ""
	p := &c.pairs
	p.mu.Lock()
	defer p.mu.Unlock()
	p.init()
	p.expire(r.At)
	pending := 0
	for _, x := range p.reqs {
		if x.State == "pending" {
			pending++
		}
	}
	if pending >= maxPending {
		return PairRequest{}, errors.New("too many machines are waiting to join; approve or deny them first")
	}
	p.reqs[r.ID] = &r
	fmt.Fprintf(os.Stderr, "takt: %s (%s) asks to join, code %s: takt approve %s, or the dashboard\n", r.Machine, from, r.Code, r.Code)
	c.triggerTick()
	return r, nil
}

// PendingPairs are the requests waiting for approval, oldest first.
func (c *Coordinator) PendingPairs() []PairRequest {
	p := &c.pairs
	p.mu.Lock()
	defer p.mu.Unlock()
	p.init()
	p.expire(time.Now())
	var out []PairRequest
	for _, r := range p.reqs {
		if r.State == "pending" {
			out = append(out, *r)
		}
	}
	sortPairs(out)
	return out
}

func sortPairs(rs []PairRequest) {
	for i := 1; i < len(rs); i++ {
		for j := i; j > 0 && rs[j].At.Before(rs[j-1].At); j-- {
			rs[j], rs[j-1] = rs[j-1], rs[j]
		}
	}
}

// DecidePair approves or denies the pending request with code. Approving
// mints the machine's token, with Run jobs here off when it asked for that,
// and records its auto-sleep and Interactive wishes for when it connects.
func (c *Coordinator) DecidePair(code string, approve bool) (PairRequest, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) == 6 {
		code = code[:3] + "-" + code[3:]
	}
	p := &c.pairs
	p.mu.Lock()
	p.init()
	p.expire(time.Now())
	var r *PairRequest
	for _, x := range p.reqs {
		if x.Code == code && x.State == "pending" {
			r = x
		}
	}
	if r == nil {
		p.mu.Unlock()
		return PairRequest{}, fmt.Errorf("no machine is waiting to join with code %s (takt approve lists them)", code)
	}
	if !approve {
		r.State = "denied"
		out := *r
		p.mu.Unlock()
		fmt.Fprintf(os.Stderr, "takt: %s may not join (denied)\n", out.Machine)
		return out, nil
	}
	p.mu.Unlock()
	tok, err := c.tokens.mintToken(joinToken{NotUsed: !r.RunJobs})
	if err != nil {
		return PairRequest{}, err
	}
	if _, ok, _ := c.store.GetMachine(r.Machine); !ok {
		_ = c.store.UpsertMachine(model.Machine{Name: r.Machine, OS: r.OS, Arch: r.Arch, AutoSleep: r.AutoSleep, Interactive: r.Interactive})
	}
	p.mu.Lock()
	r.State, r.token = "approved", tok
	out := *r
	p.mu.Unlock()
	fmt.Fprintf(os.Stderr, "takt: %s may join (approved)\n", out.Machine)
	return out, nil
}

// pairAnswer is what a waiting machine hears.
type pairAnswer struct {
	State string   `json:"state"`
	Token string   `json:"token,omitempty"`
	URLs  []string `json:"urls,omitempty"`
}

// pollPair answers the machine waiting on id; the token goes out once.
func (c *Coordinator) pollPair(id string) pairAnswer {
	p := &c.pairs
	p.mu.Lock()
	defer p.mu.Unlock()
	p.init()
	p.expire(time.Now())
	r := p.reqs[id]
	if r == nil {
		return pairAnswer{State: "expired"}
	}
	a := pairAnswer{State: r.State}
	if r.State == "approved" && r.token != "" {
		a.Token, a.URLs = r.token, c.linkURLs("")
		delete(p.reqs, id)
	}
	if r.State == "denied" {
		delete(p.reqs, id)
	}
	return a
}

// addPairRoutes serves pairing on the link port, which machines reach
// before they have a token.
func (c *Coordinator) addPairRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /discover", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]string{"name": c.selfName(), "version": model.BuildVersion}, nil)
	})
	mux.HandleFunc("POST /pair", func(w http.ResponseWriter, r *http.Request) {
		var req PairRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		out, err := c.askPair(req, host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, map[string]string{"id": out.ID, "code": out.Code, "coordinator": c.selfName()}, nil)
	})
	mux.HandleFunc("GET /pair/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, c.pollPair(r.PathValue("id")), nil)
	})
}

// AdvertiseOnLAN publishes the coordinator on the local network (DNS-SD,
// _takt._tcp) until ctx ends, for the installer's wizard to find, once it
// listens for workers. TAKT_NO_ADVERTISE=1 keeps it quiet.
func (c *Coordinator) AdvertiseOnLAN(ctx context.Context) {
	if os.Getenv("TAKT_NO_ADVERTISE") == "1" {
		return
	}
	port := ""
	for port == "" {
		c.mu.Lock()
		port = c.linkPort
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
	name := c.selfName()
	if name == "" {
		name, _ = os.Hostname()
	}
	var p int
	fmt.Sscan(port, &p)
	ad := discover.Advert{Name: name, Port: p, TXT: map[string]string{"pin": c.linkPin, "version": model.BuildVersion}}
	if err := discover.Advertise(ctx, ad); err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "takt: not advertising on the local network (%v); machines join with takt join-command's line\n", err)
	}
}

// JoinCode is the code a machine's installer takes instead of asking to
// join: the coordinator's addresses, its key pin and a fresh token, in one
// word to paste (takt-join-...). Like a join line, it is a secret.
func (c *Coordinator) JoinCode(opts JoinOptions) (string, error) {
	if c.linkPin == "" {
		return "", errors.New("the coordinator isn't listening for workers (takt serve --link)")
	}
	tok, err := c.tokens.mintToken(joinToken{NotUsed: opts.NotUsed, Ephemeral: opts.Ephemeral})
	if err != nil {
		return "", err
	}
	urls := c.linkURLs("")
	if opts.Host != "" {
		if base, err := joinBase(opts.Host, c.linkPort); err == nil {
			urls = append([]string{base}, urls...)
		}
	}
	raw, _ := json.Marshal(link.WorkerConfig{URL: urls[0], URLs: urls, Token: tok, Pin: c.linkPin})
	return "takt-join-" + base64.RawURLEncoding.EncodeToString(raw), nil
}

// ParseJoinCode reads a join code into the worker config it carries.
func ParseJoinCode(code string) (link.WorkerConfig, error) {
	var cfg link.WorkerConfig
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(code), "takt-join-"))
	if err != nil || !strings.HasPrefix(strings.TrimSpace(code), "takt-join-") {
		return cfg, errors.New("that isn't a join code (takt join-command prints one: takt-join-...)")
	}
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg.Token == "" || cfg.Pin == "" || cfg.URL == "" {
		return link.WorkerConfig{}, errors.New("that join code is incomplete; print a new one with takt join-command")
	}
	return cfg, nil
}

func pairsForStatus(rs []PairRequest) []model.PairPending {
	var out []model.PairPending
	for _, r := range rs {
		out = append(out, model.PairPending{Code: r.Code, Machine: r.Machine, OS: r.OS, From: r.From, At: r.At})
	}
	return out
}
