package discover

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"takt.now/takt/internal/link"
)

// Coordinator is one that answered at an address, with the key it showed.
type Coordinator struct {
	Name, Addr, Pin string
}

// Probe reads the key and the name of the coordinator at addr.
func Probe(ctx context.Context, addr string) (Coordinator, error) {
	d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 2 * time.Second}, Config: &tls.Config{InsecureSkipVerify: true}} // the pin is read here, then checked on every call
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return Coordinator{}, err
	}
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	conn.Close()
	if len(certs) == 0 {
		return Coordinator{}, errors.New("no certificate")
	}
	pin := link.PinOf(certs[0])
	name, err := NameAt(ctx, "https://"+addr, pin)
	return Coordinator{Name: name, Addr: addr, Pin: pin}, err
}

// NameAt asks the coordinator at base, which must hold the key pin, for its
// name.
func NameAt(ctx context.Context, base, pin string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/discover", nil)
	if err != nil {
		return "", err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second, Transport: link.PinnedTransport(pin)}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("it answered %s", resp.Status)
	}
	var info struct{ Name string }
	err = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&info)
	return info.Name, err
}
