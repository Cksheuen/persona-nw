package evawatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ErrDigestMissing marks a 404 from the digest endpoint: the digest part of the
// briefing is omitted, never an error. Timeouts and bad JSON stay ordinary
// errors and are treated the same way by the caller.
var ErrDigestMissing = errors.New("eva digest endpoint not found")

// Client reads the eva core over loopback only. Every request has a 2 s budget
// (spec: short timeouts); the transport refuses non-loopback dial addresses,
// uses no proxy and never follows redirects.
type Client struct {
	baseURL   string
	principal string
	http      *http.Client
	timeout   time.Duration
}

// NewClient validates rawURL as a loopback http base and builds the client.
func NewClient(rawURL, principal string) (*Client, error) {
	base, err := LoopbackURL(rawURL)
	if err != nil {
		return nil, err
	}
	return &Client{baseURL: base, principal: strings.TrimSpace(principal), http: LoopbackHTTPClient(), timeout: DefaultFetchTimeout()}, nil
}

// WithHTTPClient overrides the transport client (tests). It is only useful
// with an httptest loopback server.
func (c *Client) WithHTTPClient(h *http.Client) *Client {
	if h != nil {
		c.http = h
	}
	return c
}

// WithTimeout overrides the per-request budget (tests shorten it).
func (c *Client) WithTimeout(d time.Duration) *Client {
	if d > 0 {
		c.timeout = d
	}
	return c
}

// FetchTasks returns the tasks active since the caller's window (the core
// applies its own since filter to task last_activity_at; limit is capped by
// the call). Tick passes a 7 d window so a stuck run on a quiet task is not
// filtered out before the rules apply their 24 h MaxAge cut.
func (c *Client) FetchTasks(ctx context.Context, since time.Time) ([]taskWire, error) {
	q := url.Values{}
	q.Set("status", "all")
	q.Set("since", since.UTC().Format(time.RFC3339))
	q.Set("limit", "200")
	if c.principal != "" {
		q.Set("principalId", c.principal)
	}
	var resp tasksResponse
	if err := c.getJSON(ctx, "/v1/agent-sessions/tasks", q, &resp); err != nil {
		return nil, err
	}
	return resp.Tasks, nil
}

// FetchDigest returns the memory digest since. A 404 yields ErrDigestMissing;
// callers omit the digest part on any error.
func (c *Client) FetchDigest(ctx context.Context, since time.Time) (*Digest, error) {
	q := url.Values{}
	q.Set("since", since.UTC().Format(time.RFC3339))
	if c.principal != "" {
		q.Set("principalId", c.principal)
	}
	var resp digestResponse
	status, err := c.getJSONStatus(ctx, "/v1/memory/digest", q, &resp)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return nil, ErrDigestMissing
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("eva /v1/memory/digest: unexpected status %d", status)
	}
	d := &Digest{
		writtenCount:    resp.Counts.Written,
		supersededCount: resp.Counts.Superseded,
		forgottenCount:  resp.Counts.Forgotten,
		entries:         make([]DigestEntry, 0, len(resp.Entries)),
	}
	for _, e := range resp.Entries {
		content := ""
		if e.Content != nil {
			content = oneLine(*e.Content) // null content stays "" and is skipped at render
		}
		at, _ := e.At.time()
		d.entries = append(d.entries, DigestEntry{action: e.Action, content: content, at: at})
	}
	return d, nil
}

func (c *Client) getJSON(ctx context.Context, path string, q url.Values, out any) error {
	status, err := c.getJSONStatus(ctx, path, q, out)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("eva %s: unexpected status %d", path, status)
	}
	return nil
}

func (c *Client) getJSONStatus(ctx context.Context, path string, q url.Values, out any) (int, error) {
	budget := c.timeout
	if budget <= 0 {
		budget = DefaultFetchTimeout()
	}
	reqCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	u := c.baseURL + path
	if enc := q.Encode(); enc != "" {
		u += "?" + enc
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// The caller decides what a non-200 means (digest 404 is a sentinel);
		// do not decode an error body.
		return resp.StatusCode, nil
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if err := dec.Decode(out); err != nil {
		return resp.StatusCode, fmt.Errorf("eva %s: decode: %w", path, err)
	}
	return resp.StatusCode, nil
}

// DefaultFetchTimeout is the single 2 s budget for eva calls.
func DefaultFetchTimeout() time.Duration { return 2 * time.Second }

// LoopbackURL is the single owner of the eva base-URL rule: http only, host
// 127.0.0.1/localhost/::1, an explicit numeric port, no userinfo/query/fragment/
// non-root path. The root assistant package's evaURLOf/evaLoopbackURL delegate
// here so the rule exists once.
func LoopbackURL(raw string) (string, error) {
	bad := errors.New("eva_url must be a loopback http URL (http://127.0.0.1:<port>)")
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return "", bad
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		return "", bad
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return "", bad
	}
	return "http://" + u.Host, nil
}

// LoopbackHTTPClient builds the strict loopback client: dial control refuses
// non-loopback resolved IPs, no proxy, no redirects, 2 s dial timeout.
func LoopbackHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: DefaultFetchTimeout(), Control: LoopbackOnly}
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DialContext:     dialer.DialContext,
			MaxIdleConns:    2,
			Proxy:           nil,
			IdleConnTimeout: 30 * time.Second,
		},
	}
}

// LoopbackOnly is the dialer Control hook: the resolved address must be a
// loopback IP. The root assistant package's evaLoopbackOnly delegates here.
func LoopbackOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("eva watch: %s is not a loopback address", host)
	}
	return nil
}
