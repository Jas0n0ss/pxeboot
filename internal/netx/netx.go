// Package netx is the tiny HTTP helper shared by catalog discovery and the
// ISO index: bounded body size, bounded redirects, cheap existence probes.
package netx

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client wraps an http.Client with the limits both probes rely on.
type Client struct {
	hc      *http.Client
	timeout time.Duration
}

// NewClient builds a client; timeout defaults to 20s.
func NewClient(timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &Client{
		hc: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > 6 {
					return fmt.Errorf("too many redirects")
				}
				return nil
			},
		},
		timeout: timeout,
	}
}

// Timeout exposes the per-call timeout.
func (c *Client) Timeout() time.Duration { return c.timeout }

// Get fetches a page and returns at most limit bytes of its body.
func (c *Client) Get(ctx context.Context, url string, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = 4 << 20
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "pxeboot-catalog/0.1")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, err
	}
	return body, nil
}

// Exists reports whether an artifact is actually served (2xx or 206). A
// one-byte range keeps multi-gigabyte ISO checks cheap.
func (c *Client) Exists(ctx context.Context, url string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Range", "bytes=0-0")
	req.Header.Set("User-Agent", "pxeboot-catalog/0.1")
	resp, err := c.hc.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	return resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent
}
