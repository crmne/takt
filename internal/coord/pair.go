package coord

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
//
// The code is made so that neither end can choose it. The machine sends
// the hash of a random number with its request (a commitment), the
// coordinator answers with a random number of its own, and only then does
// the machine reveal its number; the code comes from both numbers and the
// coordinator's key pin. A machine in the middle, which answers the
// installer with its own key and passes the request on, can't make the two
// codes match: it must give its number before it knows the machine's, and
// commit to the real coordinator before it knows that one's, so each try
// is a one-in-a-billion guess, and the tries are few (maxPending).
//
// An installer from before this (no commitment) still joins, with a code
// from the coordinator's key and the request's id, which the coordinator
// chooses. Such an installer can be fooled by a coordinator in the middle
// (it takes whatever id it is given), which only a newer installer fixes;
// refusing it here would protect nobody.

// PairWait is how long a request waits for approval.
var PairWait = 15 * time.Minute

// pairRevealWait is how long a request waits for the machine to reveal its
// number. The installer does it at once, so this is short: a request never
// revealed is a guess thrown away, and this bounds how many fit in the time
// a real request waits.
var pairRevealWait = time.Minute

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
	State       string    `json:"state"` // asked (not revealed yet), pending, approved, denied
	// Commit is the hash of the machine's random number (PairCommit); empty
	// from an installer older than the two-number code.
	Commit string `json:"commit,omitempty"`
	// Fleet is set when the machine runs a fleet of its own that merges into
	// this one (takt fleet merge): its coordinator's key pin. With are that
	// fleet's other machines, which the same approval lets in.
	Fleet  string            `json:"fleet,omitempty"`
	With   []PairMachine     `json:"with,omitempty"`
	nonce  string            // the coordinator's random number
	token  string            // minted on approval, handed over once
	tokens map[string]string // With's, by machine
}

// PairMachine is a machine a merging fleet brings along, and the settings it
// keeps.
type PairMachine struct {
	Name        string `json:"name"`
	OS          string `json:"os,omitempty"`
	Arch        string `json:"arch,omitempty"`
	RunJobs     bool   `json:"run_jobs"`
	AutoSleep   bool   `json:"auto_sleep,omitempty"`
	Interactive *bool  `json:"interactive,omitempty"`
}

func (r PairRequest) names() []string {
	var out []string
	for _, m := range r.With {
		out = append(out, m.Name)
	}
	return out
}

// maxPairWith bounds the machines one approval lets in.
const maxPairWith = 64

type pairings struct {
	mu   sync.Mutex
	reqs map[string]*PairRequest
}

func (p *pairings) init() {
	if p.reqs == nil {
		p.reqs = map[string]*PairRequest{}
	}
}

// expire drops requests past PairWait, and those never revealed past
// pairRevealWait; caller holds mu.
func (p *pairings) expire(now time.Time) {
	for id, r := range p.reqs {
		if age := now.Sub(r.At); age > PairWait || (r.State == "asked" && age > pairRevealWait) {
			delete(p.reqs, id)
		}
	}
}

// count is how many requests are in state; caller holds mu.
func (p *pairings) count(state string) int {
	n := 0
	for _, r := range p.reqs {
		if r.State == state {
			n++
		}
	}
	return n
}

// PairNonce is a fresh random number for one end of a pairing.
func PairNonce() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// PairCommit is what a machine sends before it reveals nonce: its hash.
func PairCommit(nonce string) string {
	sum := sha256.Sum256([]byte("takt-pair-commit\x00" + nonce))
	return hex.EncodeToString(sum[:])
}

// PairCode is the code both ends show: from the coordinator's key pin and
// both ends' random numbers, six characters in two groups.
func PairCode(pin, coordNonce, machineNonce string) string {
	return codeOf(sha256.Sum256([]byte("takt-pair-2\x00" + pin + "\x00" + coordNonce + "\x00" + machineNonce)))
}

// oldPairCode is the code for an installer that sent no commitment: from
// the coordinator's key pin and the request's id.
func oldPairCode(pin, id string) string {
	return codeOf(sha256.Sum256([]byte("takt-pair\x00" + pin + "\x00" + id)))
}

func codeOf(sum [sha256.Size]byte) string {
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

// askPair records a request to join. One with a commitment waits for the
// machine's number (revealPair) before it has a code and anyone sees it.
func (c *Coordinator) askPair(r PairRequest, from string) (PairRequest, error) {
	if !machineName.MatchString(r.Machine) || r.Machine == legacyLocal {
		return PairRequest{}, fmt.Errorf("%q isn't a machine name Takt takes (lowercase letters, digits and -)", r.Machine)
	}
	if _, ok, _ := c.store.GetMachine(r.Machine); ok {
		return PairRequest{}, fmt.Errorf("a machine called %s is in the fleet already: choose another name", r.Machine)
	}
	if err := c.checkPairWith(&r); err != nil {
		return PairRequest{}, err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return PairRequest{}, err
	}
	r.ID = hex.EncodeToString(b)
	r.From, r.At, r.token = from, time.Now(), ""
	r.State, r.Code, r.nonce = "pending", oldPairCode(c.linkPin, r.ID), ""
	if r.Commit != "" {
		if len(r.Commit) != 2*sha256.Size {
			return PairRequest{}, errors.New("bad request")
		}
		nonce, err := PairNonce()
		if err != nil {
			return PairRequest{}, err
		}
		r.State, r.Code, r.nonce = "asked", "", nonce
	}
	p := &c.pairs
	p.mu.Lock()
	defer p.mu.Unlock()
	p.init()
	p.expire(r.At)
	if p.count("pending") >= maxPending {
		return PairRequest{}, errTooManyPairs
	}
	if p.count("asked") >= maxPending {
		return PairRequest{}, errors.New("too many machines are asking to join at once; try again in a minute")
	}
	p.reqs[r.ID] = &r
	if r.State == "pending" {
		c.announcePair(r)
	}
	return r, nil
}

// checkPairWith checks the machines a merging fleet brings, and leaves out
// those of a name this fleet has already: they stay as they are here.
func (c *Coordinator) checkPairWith(r *PairRequest) error {
	if len(r.With) > maxPairWith || len(r.With) > 0 && (r.Fleet == "" || r.Commit == "") {
		return errors.New("bad request")
	}
	seen := map[string]bool{r.Machine: true}
	var with []PairMachine
	for _, m := range r.With {
		if !machineName.MatchString(m.Name) || m.Name == legacyLocal || seen[m.Name] {
			return errors.New("bad request")
		}
		seen[m.Name] = true
		if _, ok, _ := c.store.GetMachine(m.Name); !ok {
			with = append(with, m)
		}
	}
	r.With = with
	return nil
}

var errTooManyPairs = errors.New("too many machines are waiting to join; approve or deny them first")

func (c *Coordinator) announcePair(r PairRequest) {
	with := ""
	if len(r.With) > 0 {
		with = " with " + strings.Join(r.names(), ", ")
	}
	fmt.Fprintf(os.Stderr, "takt: %s (%s) asks to join%s, code %s: takt approve %s, or the dashboard\n", r.Machine, r.From, with, r.Code, r.Code)
	c.triggerTick()
}

// revealPair takes the machine's number for request id. When it is the one
// the machine committed to, the request gets its code and waits for
// approval. A request is revealed once; a wrong number ends it.
func (c *Coordinator) revealPair(id, machineNonce string) (PairRequest, error) {
	p := &c.pairs
	p.mu.Lock()
	defer p.mu.Unlock()
	p.init()
	p.expire(time.Now())
	r := p.reqs[id]
	if r == nil || r.State != "asked" {
		return PairRequest{}, errors.New("the request expired; run the installer again")
	}
	if subtle.ConstantTimeCompare([]byte(PairCommit(machineNonce)), []byte(r.Commit)) != 1 {
		delete(p.reqs, id)
		return PairRequest{}, errors.New("that isn't the number this request was made with")
	}
	if p.count("pending") >= maxPending {
		delete(p.reqs, id)
		return PairRequest{}, errTooManyPairs
	}
	r.State, r.Code = "pending", PairCode(c.linkPin, r.nonce, machineNonce)
	c.announcePair(*r)
	return *r, nil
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
	// The token joins as the name that was approved, and no other.
	tok, err := c.letIn(PairMachine{Name: r.Machine, OS: r.OS, Arch: r.Arch, RunJobs: r.RunJobs, AutoSleep: r.AutoSleep, Interactive: r.Interactive})
	if err != nil {
		return PairRequest{}, err
	}
	with := map[string]string{}
	for _, m := range r.With {
		if _, ok, _ := c.store.GetMachine(m.Name); ok {
			continue // it joined by itself meanwhile
		}
		if with[m.Name], err = c.letIn(m); err != nil {
			return PairRequest{}, err
		}
	}
	if r.Fleet != "" {
		c.others.mu.Lock()
		delete(c.others.found, r.Fleet) // found again if it doesn't merge after all
		c.others.mu.Unlock()
	}
	p.mu.Lock()
	r.State, r.token, r.tokens = "approved", tok, with
	out := *r
	p.mu.Unlock()
	fmt.Fprintf(os.Stderr, "takt: %s may join (approved)\n", out.Machine)
	return out, nil
}

// letIn mints the token machine m joins with, and records its settings.
func (c *Coordinator) letIn(m PairMachine) (string, error) {
	tok, err := c.tokens.mintToken(joinToken{NotUsed: !m.RunJobs, For: m.Name})
	if err != nil {
		return "", err
	}
	if _, ok, _ := c.store.GetMachine(m.Name); !ok {
		_ = c.store.UpsertMachine(model.Machine{Name: m.Name, OS: m.OS, Arch: m.Arch, AutoSleep: m.AutoSleep, Interactive: m.Interactive})
	}
	return tok, nil
}

// AskToJoin is the installer's side of a request: it asks the coordinator
// at addr, whose key pin it read, to let this machine join, and returns the
// request's id and the code to compare. name is what to call the
// coordinator in errors.
func AskToJoin(ctx context.Context, addr, pin, name string, req PairRequest) (id, code string, err error) {
	nonce, err := PairNonce()
	if err != nil {
		return "", "", err
	}
	req.Commit = PairCommit(nonce)
	var asked struct{ ID, Nonce string }
	if err := pairCall(ctx, pin, "https://"+addr+"/pair", req, &asked); err != nil {
		return "", "", err
	}
	if asked.ID == "" || asked.Nonce == "" {
		// A coordinator from before the two-number code would have this
		// machine show a code the coordinator chose alone, which is what an
		// impostor needs, so there is no falling back to it.
		return "", "", fmt.Errorf("%s runs an older Takt, whose approval code this installer can't trust: update Takt there, or join with a code from takt join-command (--join)", name)
	}
	var revealed struct{ Code string }
	if err := pairCall(ctx, pin, "https://"+addr+"/pair/"+asked.ID+"/reveal", map[string]string{"nonce": nonce}, &revealed); err != nil {
		return "", "", err
	}
	code = PairCode(pin, asked.Nonce, nonce)
	if revealed.Code != code {
		return "", "", fmt.Errorf("%s answered with another key than it showed; not joining", name)
	}
	return asked.ID, code, nil
}

// pairCall posts in to url over TLS pinned to pin, and reads the answer.
func pairCall(ctx context.Context, pin, url string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second, Transport: link.PinnedTransport(pin)}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1000))
		return errors.New(strings.TrimSpace(string(msg)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// pairAnswer is what a waiting machine hears.
type pairAnswer struct {
	State string            `json:"state"`
	Token string            `json:"token,omitempty"`
	URLs  []string          `json:"urls,omitempty"`
	With  map[string]string `json:"with,omitempty"` // a merging fleet's other machines' tokens
}

// PairAnswer is what a waiting machine hears.
type PairAnswer = pairAnswer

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
		a.Token, a.URLs, a.With = r.token, c.linkURLs(""), r.tokens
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
		writeJSON(w, map[string]string{"name": c.fleetName(), "version": model.BuildVersion}, nil)
	})
	mux.HandleFunc("POST /pair", func(w http.ResponseWriter, r *http.Request) {
		var req PairRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		out, err := c.askPair(req, host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		// code for an installer that sent no commitment, nonce for one that did.
		writeJSON(w, map[string]string{"id": out.ID, "code": out.Code, "nonce": out.nonce, "coordinator": c.selfName()}, nil)
	})
	mux.HandleFunc("POST /pair/{id}/reveal", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nonce string `json:"nonce"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		out, err := c.revealPair(r.PathValue("id"), req.Nonce)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, map[string]string{"code": out.Code}, nil)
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
	name := c.fleetName()
	var p int
	fmt.Sscan(port, &p)
	ad := discover.Advert{Name: name, Port: p, TXT: map[string]string{"pin": c.linkPin, "version": model.BuildVersion}}
	// At boot this can start before the network does, and a network can go
	// and come back: it tries again until it works.
	said := false
	for {
		err := advertise(ctx, ad)
		if ctx.Err() != nil {
			return
		}
		if err != nil && !said {
			fmt.Fprintf(os.Stderr, "takt: not advertising on the local network yet (%v); trying again until it works. Machines join with takt join-command's line meanwhile\n", err)
			said = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(advertiseRetry):
		}
	}
}

// Tests replace these.
var (
	advertise      = discover.Advertise
	advertiseRetry = 30 * time.Second
)

// JoinCode is the code a machine's installer takes instead of asking to
// join: the coordinator's addresses, its key pin and a fresh token, in one
// word to paste (takt-join-...). Like a join line, it is a secret.
func (c *Coordinator) JoinCode(opts JoinOptions) (string, error) {
	if c.linkPin == "" {
		return "", errors.New("the coordinator isn't listening for workers (takt serve --link)")
	}
	x, err := opts.token()
	if err != nil {
		return "", err
	}
	tok, err := c.tokens.mintToken(x)
	if err != nil {
		return "", err
	}
	urls := c.linkURLs("")
	if opts.Host != "" {
		if base, err := joinBase(opts.Host, c.linkPort); err == nil {
			urls = append([]string{base}, urls...)
		}
	}
	raw, _ := json.Marshal(link.WorkerConfig{URL: urls[0], URLs: urls, Token: tok, Pin: c.linkPin, Name: opts.Name})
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
		out = append(out, model.PairPending{Code: r.Code, Machine: r.Machine, OS: r.OS, From: r.From, At: r.At, With: r.names()})
	}
	return out
}
