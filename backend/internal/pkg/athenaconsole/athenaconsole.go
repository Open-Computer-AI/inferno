// Package athenaconsole connects the admin Accounts page to the Athena token service (OC-466).
//
// On the Athena console install, every account row is a mirror of one account held by the Athena token service on
// another host: the row carries extra.athena_slot ("a0", "a1", ...) and NO credentials. This install must never hold
// a sign-in for those accounts (two refreshers of one account log each other out), so the three buttons that would act
// with this install's own sign-in (query reset credits, reset, pause/resume) go to the console relay instead:
//
//	GET  {relay}/accounts              banked resets and state for every account
//	POST {relay}/account/<n>/reset     the token service redeems one banked reset with its own sign-in
//	POST {relay}/account/<n>/rotation  {"in_rotation": bool}: resume / pause account n
//
// Configured by ATHENA_CONSOLE_RELAY_URL and ATHENA_CONSOLE_RELAY_KEY_FILE (header x-console-key). Unset = nil client:
// every handler behaves exactly as upstream.
package athenaconsole

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Client talks to the console relay.
type Client struct {
	URL  string
	Key  string
	HTTP *http.Client
}

var (
	mu     sync.Mutex
	shared *Client
	warned time.Time
	slotRe = regexp.MustCompile(`^a(\d{1,3})$`)
)

// Configured reports whether this install is set up as an Athena console (ATHENA_CONSOLE_RELAY_URL and
// ATHENA_CONSOLE_RELAY_KEY_FILE both set). A configured install never acts on a mirror row with its own sign-in, even
// while the relay client cannot be built (FromEnv nil): those requests fail instead.
func Configured() bool {
	return strings.TrimSpace(os.Getenv("ATHENA_CONSOLE_RELAY_URL")) != "" &&
		strings.TrimSpace(os.Getenv("ATHENA_CONSOLE_RELAY_KEY_FILE")) != ""
}

// FromEnv returns the relay client, or nil when the relay is not configured or its key file cannot be read yet. The key
// file is read on every call (it is a few bytes), so a failed read is never cached and a rotated key is used at once.
func FromEnv() *Client {
	if !Configured() {
		return nil
	}
	url := strings.TrimRight(strings.TrimSpace(os.Getenv("ATHENA_CONSOLE_RELAY_URL")), "/")
	raw, err := os.ReadFile(strings.TrimSpace(os.Getenv("ATHENA_CONSOLE_RELAY_KEY_FILE")))
	key := strings.TrimSpace(string(raw))
	mu.Lock()
	defer mu.Unlock()
	if err == nil && key != "" {
		if shared == nil || shared.Key != key || shared.URL != url {
			shared = &Client{URL: url, Key: key, HTTP: &http.Client{Timeout: 45 * time.Second}}
		}
		return shared
	}
	shared = nil
	if time.Since(warned) > time.Minute {
		warned = time.Now()
		slog.Error("athena_console_relay_key_unreadable", "empty", err == nil)
	}
	return nil
}

// Slot returns the token service's account index for a mirrored row (extra.athena_slot "aN"), or false.
func Slot(extra map[string]any) (int, bool) {
	s, _ := extra["athena_slot"].(string)
	m := slotRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

// StatusError is a non-2xx answer from the relay; Body holds its decoded JSON (may be empty).
type StatusError struct {
	Status int
	Body   map[string]any
}

func (e *StatusError) Error() string {
	if reason, _ := e.Body["refused"].(string); reason != "" {
		return "token service refused: " + reason
	}
	if msg, _ := e.Body["error"].(string); msg != "" {
		return fmt.Sprintf("token service answered %d: %s", e.Status, msg)
	}
	return fmt.Sprintf("token service answered %d", e.Status)
}

func (c *Client) do(ctx context.Context, method, path string, body any) (map[string]any, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-console-key", c.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("console relay unreachable: %w", err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if len(bytes.TrimSpace(raw)) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return out, &StatusError{Status: resp.StatusCode, Body: out}
	}
	return out, nil
}

// Account returns account n as the relay reports it.
func (c *Client) Account(ctx context.Context, n int) (map[string]any, error) {
	out, err := c.do(ctx, http.MethodGet, "/accounts", nil)
	if err != nil {
		return nil, err
	}
	list, _ := out["accounts"].([]any)
	for _, item := range list {
		a, _ := item.(map[string]any)
		if idx, ok := a["account"].(float64); ok && int(idx) == n {
			return a, nil
		}
	}
	return nil, &StatusError{Status: http.StatusNotFound, Body: map[string]any{"error": "unknown account"}}
}

// Reset asks the token service to redeem one banked reset for account n.
func (c *Client) Reset(ctx context.Context, n int) (map[string]any, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/account/%d/reset", n), map[string]any{})
}

// SetRotation resumes (true) or pauses (false) account n on the token service.
func (c *Client) SetRotation(ctx context.Context, n int, in bool) (map[string]any, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/account/%d/rotation", n), map[string]any{"in_rotation": in})
}

// StartAdd asks the relay to start a device sign-in for a new token-service account (OC-482 item 2). The sign-in lands
// in the token service's own account folder: it stays the only holder.
func (c *Client) StartAdd(ctx context.Context, name string) (map[string]any, error) {
	return c.do(ctx, http.MethodPost, "/account/add", map[string]any{"name": name})
}

// StartReauth (OC-625) signs an EXISTING account in again: the token service stages the new sign-in and swaps it in
// only when it succeeds (account_tool.py reauth). Same status route as an add.
func (c *Client) StartReauth(ctx context.Context, name string) (map[string]any, error) {
	return c.do(ctx, http.MethodPost, "/account/add", map[string]any{"name": name, "reauth": true})
}

// AddStatus reports a started add: state, and while waiting the verification link and the one-time user code.
func (c *Client) AddStatus(ctx context.Context, name string) (map[string]any, error) {
	return c.do(ctx, http.MethodGet, "/account/add/"+url.PathEscape(name), nil)
}

// Capacity returns live voice capacity across Token Authority accounts and Agent 37 regional call boxes.
func (c *Client) Capacity(ctx context.Context) (map[string]any, error) {
	return c.do(ctx, http.MethodGet, "/capacity", nil)
}

// RefreshAccounts triggers an immediate live usage poll on the token authority and returns refreshed capacity.
func (c *Client) RefreshAccounts(ctx context.Context) (map[string]any, error) {
	return c.do(ctx, http.MethodPost, "/accounts/refresh", map[string]any{})
}

// ResetBulk redeems one banked reset on each eligible low/rate-limited (or explicitly listed) paid account.
func (c *Client) ResetBulk(ctx context.Context, body map[string]any) (map[string]any, error) {
	if body == nil {
		body = map[string]any{}
	}
	return c.do(ctx, http.MethodPost, "/accounts/reset-bulk", body)
}

// HealStaleBoxes safely sleeps stale no-heartbeat Agent 37 boxes (live == 0, stale_s >= 300).
func (c *Client) HealStaleBoxes(ctx context.Context) (map[string]any, error) {
	return c.do(ctx, http.MethodPost, "/fleet/heal-stale", map[string]any{})
}

// Int reads a JSON number field as an int (0 when absent).
func Int(m map[string]any, key string) int {
	if v, ok := m[key].(float64); ok {
		return int(v)
	}
	return 0
}

// String reads a JSON string field ("" when absent).
func String(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// ResetApplied reports whether the token service's reset answer means one reset was redeemed. The token service passes
// the consume reply's own code through (or the HTTP status when the reply has none), "http_<status>" when the provider
// refused, and the error's class name when it could not reach it. Like upstream's ResetCredit, any successful reply
// counts except the code "no_credit"; a status given as a number (or a numeric string) counts only when it is 2xx.
func ResetApplied(out map[string]any) bool {
	switch v := out["result"].(type) {
	case float64:
		return v >= 200 && v < 300
	case string:
		t := strings.TrimSpace(v)
		// A capitalised result is a Python exception class name (the authority's redeem() returns type(error).__name__
		// for OSError / ValueError, e.g. RemoteDisconnected when the connection drops mid-consume): never applied.
		if r, _ := utf8.DecodeRuneInString(t); unicode.IsUpper(r) {
			return false
		}
		c := strings.ToLower(t)
		if n, err := strconv.Atoi(c); err == nil {
			return n >= 200 && n < 300
		}
		return c != "" && c != "no_credit" && !strings.HasPrefix(c, "http_") &&
			!strings.HasSuffix(c, "error") && !strings.Contains(c, "timeout")
	}
	return false
}
