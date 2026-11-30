package admin

import (
	"encoding/json"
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
	h := &OpenAIOAuthHandler{adminService: stub}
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
	if out.Data.RateLimitResetCredits == nil || out.Data.RateLimitResetCredits.AvailableCount != 2 || !out.Data.CachePersisted {
		t.Fatalf("body: %s", rec.Body.String())
	}
}

func TestAthenaConsoleResetGoesToTheTokenService(t *testing.T) {
	var calls []relayCall
	stub := newStubAdminService()
	mirror(stub)
	withRelay(t, fakeRelay(t, &calls, "ok"))
	h := &OpenAIOAuthHandler{adminService: stub}
	c, rec := ginCtx()
	if !h.athenaConsoleReset(c, 7) || rec.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	if calls[0].path != "/account/3/reset" {
		t.Fatalf("calls: %v", calls)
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
