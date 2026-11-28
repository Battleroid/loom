// Package syncclient calls the sync sidecar's internal API
// (docs/contracts.md, "Internal API: sync"): flush a doc, kick sockets,
// encode a projection into Yjs state (import) and project state to JSON
// (export). Every call carries the internal bearer.
package syncclient

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client talks to the sidecar at BaseURL (LOOM_SYNC_INTERNAL_URL).
type Client struct {
	base   string
	bearer string
	http   *http.Client
}

// New returns a client. hc nil uses one with a 30 s timeout.
func New(baseURL, bearer string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), bearer: bearer, http: hc}
}

// Error is a non-2xx answer from the sidecar.
type Error struct {
	Status int
	Body   string
}

func (e *Error) Error() string { return fmt.Sprintf("sync: %d %s", e.Status, e.Body) }

// Kick says which sockets to close. Set UserID, LinkID or All. With NewRole
// the sockets close with 4012 (fetch a new ticket); without, 4003.
type Kick struct {
	UserID  string `json:"userId,omitempty"`
	LinkID  string `json:"linkId,omitempty"`
	All     bool   `json:"all,omitempty"`
	NewRole string `json:"newRole,omitempty"`
	Gone    bool   `json:"gone,omitempty"` // with All: the board was deleted (4004, not 4003)
}

// Refs are the media and unfurl ids a document references.
type Refs struct {
	Media   []string `json:"media"`
	Unfurls []string `json:"unfurls"`
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.bearer)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return &Error{Status: res.StatusCode, Body: strings.TrimSpace(string(b))}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("sync: decode %s: %w", path, err)
	}
	return nil
}

func docPath(boardID, action string) string {
	return "/internal/docs/" + url.PathEscape(boardID) + "/" + action
}

// Flush asks the sidecar to persist the board's pending updates and a fresh
// snapshot. It is a no-op for a doc that isn't loaded.
func (c *Client) Flush(ctx context.Context, boardID string) error {
	return c.do(ctx, http.MethodPost, docPath(boardID, "flush"), nil, nil)
}

// Kick closes matching sockets on the board.
func (c *Client) Kick(ctx context.Context, boardID string, k Kick) error {
	if k.UserID == "" && k.LinkID == "" && !k.All {
		return errors.New("sync: kick needs a user, a link or all")
	}
	return c.do(ctx, http.MethodPost, docPath(boardID, "kick"), k, nil)
}

// Encode builds Yjs state from a projection (docschema.fromJSON).
func (c *Client) Encode(ctx context.Context, projection json.RawMessage) ([]byte, error) {
	var out struct {
		State string `json:"state"`
	}
	if err := c.do(ctx, http.MethodPost, "/internal/encode", map[string]json.RawMessage{"projection": projection}, &out); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(out.State)
}

// Project turns Yjs state into its projection and refs (docschema.toJSON, collectRefs).
func (c *Client) Project(ctx context.Context, state []byte) (json.RawMessage, Refs, error) {
	var out struct {
		Projection json.RawMessage `json:"projection"`
		Refs       Refs            `json:"refs"`
	}
	err := c.do(ctx, http.MethodPost, "/internal/project", map[string]string{"state": base64.StdEncoding.EncodeToString(state)}, &out)
	return out.Projection, out.Refs, err
}

// Healthy reports whether the sidecar answers GET /healthz.
func (c *Client) Healthy(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/healthz", nil, nil)
}
