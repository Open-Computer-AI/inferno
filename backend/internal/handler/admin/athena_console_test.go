//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/athenaconsole"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type relayCall struct {
	path string
	body map[string]any
}

func fakeRelay(t *testing.T, calls *[]relayCall, resetResult string) *athenaconsole.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		*calls = append(*calls, relayCall{r.URL.Path, body})
		switch r.URL.Path {
		case "/accounts":
			_, _ = w.Write([]byte(`{"accounts":[{"account":3,"email":"x@example.test","plan":"plus","weekly_resets":2}]}`))
		case "/account/3/reset":
			_, _ = w.Write([]byte(`{"result":"` + resetResult + `"}`))
		default:
			_, _ = w.Write([]byte(`{"in_rotation":false}`))
		}
	}))
	t.Cleanup(srv.Close)
	return &athenaconsole.Client{URL: srv.URL, Key: "k", HTTP: srv.Client()}
}

func withRelay(t *testing.T, c *athenaconsole.Client) {
	t.Helper()
	old := athenaConsoleClient
	athenaConsoleClient = func() *athenaconsole.Client { return c }
	t.Cleanup(func() { athenaConsoleClient = old })
}

func ginCtx() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	return c, rec
}

func mirror(stub *stubAdminService) {
	stub.getAccountResult = &service.Account{ID: 7, Name: "a3", Status: service.StatusActive,
		Extra: map[string]any{"athena_slot": "a3"}}
}

func TestAthenaConsoleIgnoresNormalRowsAndUnconfiguredRelay(t *testing.T) {
	var calls []relayCall
	stub := newStubAdminService() // a normal row: no athena_slot
	withRelay(t, fakeRelay(t, &calls, "ok"))
	h := &OpenAIOAuthHandler{adminService: stub}
	c, _ := ginCtx()
	if h.athenaConsoleQuota(c, 7, true) || h.athenaConsoleReset(c, 7) {
		t.Fatal("a normal row must take upstream's path")
	}
	mirror(stub)
	withRelay(t, nil) // relay not configured: upstream's path even for a mirrored row
	if h.athenaConsoleReset(c, 7) || len(calls) != 0 {
		t.Fatalf("no relay configured must mean upstream's path; calls=%v", calls)
	}
}

func TestAthenaConsoleQuotaReportsBankedResets(t *testing.T) {
	var calls []relayCall
	stub := newStubAdminService()
	mirror(stub)
	withRelay(t, fakeRelay(t, &calls, "ok"))
	quota := &openAIQuotaWorkflowStub{}
	h := &OpenAIOAuthHandler{adminService: stub, quotaService: quota}
	c, rec := ginCtx()
	if !h.athenaConsoleQuota(c, 7, true) {
		t.Fatal("mirror row not handled")
	}
	var out struct {
		Data openAIQuotaRefreshResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Data.RateLimitResetCredits == nil || out.Data.RateLimitResetCredits.AvailableCount != 2 || out.Data.CachePersisted ||
		out.Data.CreditsCachePersisted || quota.cacheCalls != 0 || quota.creditsCacheCalls != 0 || quota.queryCalls != 0 {
		t.Fatalf("mirror refresh: token-service count, no local write, no claim of one: body %s quota %+v", rec.Body.String(), quota)
	}
}

func TestAthenaConsoleResetGoesToTheTokenService(t *testing.T) {
	var calls []relayCall
	stub := newStubAdminService()
	mirror(stub)
	withRelay(t, fakeRelay(t, &calls, "ok"))
	rec0 := &openAIAccountStateRecovererStub{}
	h := &OpenAIOAuthHandler{adminService: stub, rateLimitService: rec0, quotaService: &openAIQuotaWorkflowStub{}}
	c, rec := ginCtx()
	if !h.athenaConsoleReset(c, 7) || rec.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	if calls[0].path != "/account/3/reset" {
		t.Fatalf("calls: %v", calls)
	}
	var out struct {
		Data openAIQuotaResetResponse `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec0.calls != 1 || rec0.accountID != 7 || rec0.lastOptions.InvalidateToken || !out.Data.AccountStateRecovered || out.Data.WarningCode != "" {
		t.Fatalf("local state must be cleared without token invalidation: %+v %s", rec0, rec.Body.String())
	}
	// Recovery failing: the reset happened, but the answer must not say the row recovered.
	rec0.err = errors.New("db down")
	c, rec = ginCtx()
	_ = h.athenaConsoleReset(c, 7)
	out.Data = openAIQuotaResetResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Data.AccountStateRecovered || out.Data.WarningCode != service.OpenAIQuotaResetWarningAccountRecoveryFailed {
		t.Fatalf("recovery failure hidden: %s", rec.Body.String())
	}

	calls = nil
	withRelay(t, fakeRelay(t, &calls, "no_credit"))
	c, rec = ginCtx()
	if !h.athenaConsoleReset(c, 7) || rec.Code != http.StatusConflict {
		t.Fatalf("no_credit must be a 409, got %d", rec.Code)
	}
}

func TestAthenaConsoleRotationSendsTheBoolean(t *testing.T) {
	var calls []relayCall
	stub := newStubAdminService()
	mirror(stub)
	withRelay(t, fakeRelay(t, &calls, "ok"))
	h := &AccountHandler{adminService: stub}
	c, _ := ginCtx()
	mirrorRow, handled := h.athenaConsoleRotation(c, 7, false)
	if !mirrorRow || handled || len(calls) != 1 || calls[0].path != "/account/3/rotation" || calls[0].body["in_rotation"] != false {
		t.Fatalf("mirror=%v handled=%v calls=%v", mirrorRow, handled, calls)
	}
}

func withConfigured(t *testing.T, on bool) {
	t.Helper()
	old := athenaConsoleConfigured
	athenaConsoleConfigured = func() bool { return on }
	t.Cleanup(func() { athenaConsoleConfigured = old })
}

// A configured console whose key cannot be read must fail a mirror row, never fall back to upstream's own sign-in.
func TestAthenaConsoleConfiguredButRelayDownFailsClosed(t *testing.T) {
	stub := newStubAdminService()
	mirror(stub)
	withRelay(t, nil)
	withConfigured(t, true)
	h := &OpenAIOAuthHandler{adminService: stub}
	c, rec := ginCtx()
	if !h.athenaConsoleReset(c, 7) || rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("reset must be refused with 503, got handled=%d %s", rec.Code, rec.Body.String())
	}
	c, rec = ginCtx()
	if !h.athenaConsoleQuota(c, 7, false) || rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("quota must be refused with 503, got %d", rec.Code)
	}
	a := &AccountHandler{adminService: stub}
	c, rec = ginCtx()
	if m, handled := a.athenaConsoleRotation(c, 7, false); !m || !handled || rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("rotation must be refused: mirror=%v handled=%v %d", m, handled, rec.Code)
	}
	// A normal row on the same install keeps upstream's path.
	plain := newStubAdminService()
	h = &OpenAIOAuthHandler{adminService: plain}
	c, _ = ginCtx()
	if h.athenaConsoleReset(c, 7) {
		t.Fatal("a normal row must take upstream's path")
	}
}

// The relay's own 401/403 must not reach the admin UI as 401/403 (its interceptor would log the operator out).
func TestAthenaConsoleRelayAuthErrorsBecome502(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":"bad console key"}`))
		}))
		stub := newStubAdminService()
		mirror(stub)
		withRelay(t, &athenaconsole.Client{URL: srv.URL, Key: "k", HTTP: srv.Client()})
		h := &OpenAIOAuthHandler{adminService: stub}
		c, rec := ginCtx()
		_ = h.athenaConsoleQuota(c, 7, false)
		srv.Close()
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("relay %d answered %d, want 502", code, rec.Code)
		}
	}
}

func TestAthenaConsoleBulkPauseRefusesMirrorRows(t *testing.T) {
	var calls []relayCall
	stub := newStubAdminService()
	mirror(stub)
	withRelay(t, fakeRelay(t, &calls, "ok"))
	h := &AccountHandler{adminService: bulkStub{stub}}
	c, rec := ginCtx()
	if !h.athenaConsoleBulkSchedulable(c, []int64{7}, false) || rec.Code != http.StatusConflict || len(calls) != 0 {
		t.Fatalf("bulk pause of a mirror row must be refused: %d calls=%v", rec.Code, calls)
	}
	c, rec = ginCtx()
	if !h.athenaConsoleBulkSchedulable(c, nil, true) || rec.Code != http.StatusConflict {
		t.Fatalf("bulk pause by filter must be refused on a console: %d", rec.Code)
	}
	plain := &AccountHandler{adminService: newStubAdminService()}
	c, _ = ginCtx()
	if plain.athenaConsoleBulkSchedulable(c, []int64{7}, false) {
		t.Fatal("normal rows must keep the bulk path")
	}
	withRelay(t, nil)
	withConfigured(t, false)
	c, _ = ginCtx()
	if h.athenaConsoleBulkSchedulable(c, []int64{7}, true) {
		t.Fatal("an install that is not a console keeps upstream's bulk path exactly")
	}
}

// bulkStub returns the configured row from the batch lookup too (the shared stub always returns plain rows).
type bulkStub struct{ *stubAdminService }

func (s bulkStub) GetAccountsByIDs(ctx context.Context, ids []int64) ([]*service.Account, error) {
	out := []*service.Account{}
	for _, id := range ids {
		a, _ := s.GetAccount(ctx, id)
		out = append(out, a)
	}
	return out, nil
}

func TestAthenaConsoleResetReturnsFreshCountAndAccountWithoutLocalWrite(t *testing.T) {
	var calls []relayCall
	stub := newStubAdminService()
	mirror(stub)
	withRelay(t, fakeRelay(t, &calls, "ok"))
	quota := &openAIQuotaWorkflowStub{}
	h := &OpenAIOAuthHandler{adminService: stub, quotaService: quota, rateLimitService: &openAIAccountStateRecovererStub{}}
	c, rec := ginCtx()
	_ = h.athenaConsoleReset(c, 7)
	var out struct {
		Data openAIQuotaResetResponse `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if !out.Data.CacheRefreshed || out.Data.Quota == nil || out.Data.Quota.RateLimitResetCredits.AvailableCount != 2 ||
		out.Data.Account == nil || quota.cacheCalls != 0 || out.Data.WarningCode != "" {
		t.Fatalf("fresh count + account, no local snapshot write: %s quota %+v", rec.Body.String(), quota)
	}
	// The read-back failing: the count is unknown, said so.
	withRelay(t, &athenaconsole.Client{URL: "http://127.0.0.1:1", Key: "k", HTTP: http.DefaultClient})
	c, rec = ginCtx()
	_ = h.athenaConsoleReset(c, 7)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("unreachable relay on reset: want 502, got %d", rec.Code)
	}
}

func TestAthenaConsoleLookupErrorsKeepUpstreamCodes(t *testing.T) {
	var calls []relayCall
	withRelay(t, fakeRelay(t, &calls, "ok"))
	h := &OpenAIOAuthHandler{adminService: &openAIResetAdminServiceStub{err: service.ErrAccountNotFound}}
	c, rec := ginCtx()
	if !h.athenaConsoleQuota(c, 404, false) || rec.Code != http.StatusNotFound || len(calls) != 0 {
		t.Fatalf("missing account on a console: want 404, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestAthenaConsoleBulkPauseUsesOneBatchLookup(t *testing.T) {
	var calls []relayCall
	stub := newStubAdminService()
	mirror(stub)
	withRelay(t, fakeRelay(t, &calls, "ok"))
	h := &AccountHandler{adminService: bulkStub{stub}}
	c, rec := ginCtx()
	if !h.athenaConsoleBulkSchedulable(c, []int64{5, 7}, false) || rec.Code != http.StatusConflict {
		t.Fatalf("a mirror in the batch must be refused: %d", rec.Code)
	}
}

// A reset spends a banked credit on the token service. If the admin's request goes away mid-call (tab closed, proxy
// cut), the spend must still reach the relay and finish: otherwise the admin sees an error for a reset that may have been
// redeemed, presses again, and a second credit is spent (main-loop review of OC-481).
func TestAthenaConsoleResetIsNotCancelledWithTheRequest(t *testing.T) {
	var calls []relayCall
	stub := newStubAdminService()
	mirror(stub)
	withRelay(t, fakeRelay(t, &calls, "ok"))
	h := &OpenAIOAuthHandler{adminService: stub, rateLimitService: &openAIAccountStateRecovererStub{}, quotaService: &openAIQuotaWorkflowStub{}}
	c, rec := ginCtx()
	ctx, cancel := context.WithCancel(c.Request.Context())
	cancel()
	c.Request = c.Request.WithContext(ctx)
	if !h.athenaConsoleReset(c, 7) || rec.Code != http.StatusOK {
		t.Fatalf("reset with a cancelled request: %d %s", rec.Code, rec.Body.String())
	}
	if len(calls) == 0 || calls[0].path != "/account/3/reset" {
		t.Fatalf("the reset never reached the token service: %v", calls)
	}
}
