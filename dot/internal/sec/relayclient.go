package sec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// Relay protocol limits, shared by the client and `dots relay`.
const (
	MaxRelayRefs     = 50
	MaxRelayBody     = 64 << 10 // request body
	maxRelayResponse = 4 << 20
)

// RelayConnectTimeout bounds the TCP connect to the relay, so an unreachable
// laptop falls through to the next unlock method quickly.
var RelayConnectTimeout = 1500 * time.Millisecond

// ReadRequest and ReadResponse are the bodies of POST /read.
type ReadRequest struct {
	Refs []string `json:"refs"`
}

type ReadResponse struct {
	Values map[string]string `json:"values,omitempty"`
	Error  string            `json:"error,omitempty"`
}

// Errors from RelayClient.Read that mean "try the next unlock method".
var (
	ErrRelayUnreachable = errors.New("relay unreachable")
	ErrRelayForbidden   = errors.New("relay refused this machine")
)

// RelayClient talks to `dots relay` on the laptop.
type RelayClient struct {
	Addr string // host:port
	HTTP *http.Client
}

// NewRelayClient returns a client with a short connect timeout and a long
// overall one (the laptop may be waiting for Touch ID). It never uses an
// HTTP proxy: the relay is on the tailnet.
func NewRelayClient(addr string) *RelayClient {
	d := &net.Dialer{Timeout: RelayConnectTimeout}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           d.DialContext,
		ResponseHeaderTimeout: 3 * time.Minute,
		MaxIdleConns:          1,
		IdleConnTimeout:       10 * time.Second,
	}
	return &RelayClient{Addr: addr, HTTP: &http.Client{Transport: tr, Timeout: 4 * time.Minute}}
}

func (c *RelayClient) url(path string) string { return "http://" + c.Addr + path }

// Health reports whether the relay answers GET /health within a couple of
// seconds.
func (c *RelayClient) Health(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/health"), nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRelayUnreachable, err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("relay health: HTTP %d", resp.StatusCode)
	}
	return nil
}

// Read asks the relay for refs in one request.
func (c *RelayClient) Read(ctx context.Context, refs []string) (map[string]string, error) {
	refs = dedupe(refs)
	if len(refs) > MaxRelayRefs {
		return nil, fmt.Errorf("relay takes at most %d refs per request, not %d", MaxRelayRefs, len(refs))
	}
	body, err := json.Marshal(ReadRequest{Refs: refs})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/read"), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// Any transport failure (refused, timed out, reset) means the relay
		// can't help right now; the caller moves on to the next method.
		return nil, fmt.Errorf("%w at %s: %v", ErrRelayUnreachable, c.Addr, err)
	}
	defer resp.Body.Close()
	var rr ReadResponse
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxRelayResponse))
	decErr := dec.Decode(&rr)
	switch {
	case resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%w (%s)", ErrRelayForbidden, rr.Error)
	case resp.StatusCode != http.StatusOK:
		msg := rr.Error
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return nil, fmt.Errorf("relay at %s: HTTP %d: %s", c.Addr, resp.StatusCode, msg)
	case decErr != nil:
		return nil, fmt.Errorf("relay at %s: bad response: %v", c.Addr, decErr)
	}
	for _, r := range refs {
		if _, ok := rr.Values[r]; !ok {
			return nil, fmt.Errorf("relay at %s: no value for %s", c.Addr, r)
		}
	}
	return rr.Values, nil
}
