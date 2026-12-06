//go:build unit

package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/athenaconsole"
	"github.com/gin-gonic/gin"
)

// fakeAddRelay answers the add routes; extra fields in its answer must never reach the browser.
func fakeAddRelay(t *testing.T, calls *[]relayCall, status int, answer string) *athenaconsole.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		*calls = append(*calls, relayCall{r.Method + " " + r.URL.Path, body})
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return &athenaconsole.Client{URL: srv.URL, Key: "k", HTTP: srv.Client()}
}

func addOn(t *testing.T, on bool) {
	t.Helper()
	old := athenaAddOn
	athenaAddOn = func() bool { return on }
	t.Cleanup(func() { athenaAddOn = old })
}

func addCtx(method, body, name string) (*gin.Context, *httptest.ResponseRecorder) {
	c, rec := ginCtx()
	c.Request = httptest.NewRequest(method, "/", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if name != "" {
		c.Params = gin.Params{{Key: "name", Value: name}}
	}
	return c, rec
}

func data(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad body %s", rec.Body.String())
	}
	return env.Data
}

func TestAthenaAddIs404WhenNotAConsole(t *testing.T) {
	addOn(t, true)
	withRelay(t, nil)
	withConfigured(t, false)
	h := &AccountHandler{}
	c, rec := addCtx(http.MethodPost, `{"name":"a10"}`, "")
	h.AthenaConsoleAddStart(c)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("start on a non-console install must be 404, got %d", rec.Code)
	}
	c, rec = addCtx(http.MethodGet, "", "a10")
	h.AthenaConsoleAddStatus(c)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status on a non-console install must be 404, got %d", rec.Code)
	}
}

func TestAthenaAddConfiguredButRelayDownFailsClosed(t *testing.T) {
	addOn(t, true)
	withRelay(t, nil)
	withConfigured(t, true)
	c, rec := addCtx(http.MethodPost, `{"name":"a10"}`, "")
	(&AccountHandler{}).AthenaConsoleAddStart(c)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d", rec.Code)
	}
}

func TestAthenaAddRejectsBadNamesBeforeTheRelay(t *testing.T) {
	addOn(t, true)
	var calls []relayCall
	withRelay(t, fakeAddRelay(t, &calls, 202, `{"name":"a10","state":"starting"}`))
	for _, body := range []string{`{"name":"../a1"}`, `{"name":"a1; rm"}`, `{"name":""}`, `not json`, `{"name":"a1234"}`} {
		c, rec := addCtx(http.MethodPost, body, "")
		(&AccountHandler{}).AthenaConsoleAddStart(c)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: want 400, got %d", body, rec.Code)
		}
	}
	c, rec := addCtx(http.MethodGet, "", "a1/../x")
	(&AccountHandler{}).AthenaConsoleAddStatus(c)
	if rec.Code != http.StatusBadRequest || len(calls) != 0 {
		t.Fatalf("bad status name must not reach the relay: %d, calls %v", rec.Code, calls)
	}
}

func TestAthenaAddStartPassesOnlyTheName(t *testing.T) {
	addOn(t, true)
	var calls []relayCall
	withRelay(t, fakeAddRelay(t, &calls, 202, `{"name":"a10","state":"starting","log":"secret-ish"}`))
	c, rec := addCtx(http.MethodPost, `{"name":"a10","extra":"--deep"}`, "")
	(&AccountHandler{}).AthenaConsoleAddStart(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d %s", rec.Code, rec.Body.String())
	}
	if len(calls) != 1 || calls[0].path != "POST /account/add" || len(calls[0].body) != 1 || calls[0].body["name"] != "a10" {
		t.Fatalf("relay must get exactly {name}: %+v", calls)
	}
	if d := data(t, rec); d["state"] != "starting" || d["log"] != nil {
		t.Fatalf("only whitelisted fields may reach the browser: %v", d)
	}
}

func TestAthenaAddStatusShowsLinkAndCode(t *testing.T) {
	addOn(t, true)
	var calls []relayCall
	withRelay(t, fakeAddRelay(t, &calls, 200, `{"name":"a10","state":"waiting_for_sign_in","age_s":4,`+
		`"verification_url":"https://auth.openai.com/codex/device","user_code":"ABCD-12345","path":"/home/x"}`))
	c, rec := addCtx(http.MethodGet, "", "a10")
	(&AccountHandler{}).AthenaConsoleAddStatus(c)
	d := data(t, rec)
	if rec.Code != http.StatusOK || calls[0].path != "GET /account/add/a10" || d["user_code"] != "ABCD-12345" ||
		d["verification_url"] != "https://auth.openai.com/codex/device" || d["path"] != nil {
		t.Fatalf("status view wrong: %d %v %v", rec.Code, calls, d)
	}
}

func TestAthenaAddRelayConflictAndAuthErrors(t *testing.T) {
	addOn(t, true)
	var calls []relayCall
	withRelay(t, fakeAddRelay(t, &calls, 409, `{"error":"another add is running"}`))
	c, rec := addCtx(http.MethodPost, `{"name":"a10"}`, "")
	(&AccountHandler{}).AthenaConsoleAddStart(c)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "another add is running") {
		t.Fatalf("409 must pass through with its reason: %d %s", rec.Code, rec.Body.String())
	}
	withRelay(t, fakeAddRelay(t, &calls, 401, `{}`))
	c, rec = addCtx(http.MethodPost, `{"name":"a10"}`, "")
	(&AccountHandler{}).AthenaConsoleAddStart(c)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("relay 401 must become 502 (never log the admin out), got %d", rec.Code)
	}
}

func TestAthenaAddSwitchOffIs404EvenOnAConsole(t *testing.T) {
	addOn(t, false)
	var calls []relayCall
	withRelay(t, fakeAddRelay(t, &calls, 202, `{"name":"a10","state":"starting"}`))
	c, rec := addCtx(http.MethodPost, `{"name":"a10"}`, "")
	(&AccountHandler{}).AthenaConsoleAddStart(c)
	if rec.Code != http.StatusNotFound || len(calls) != 0 {
		t.Fatalf("switch off must be 404 and never reach the relay: %d %v", rec.Code, calls)
	}
}

func reauthOn(t *testing.T, on bool) {
	t.Helper()
	old := athenaReauthOn
	athenaReauthOn = func() bool { return on }
	t.Cleanup(func() { athenaReauthOn = old })
}

// OC-625: re-authorize an existing account through the same start route.
func TestAthenaReauthSwitchOffIs404AndNeverReachesTheRelay(t *testing.T) {
	addOn(t, true)
	reauthOn(t, false)
	var calls []relayCall
	withRelay(t, fakeAddRelay(t, &calls, 202, `{"name":"a9","state":"starting","mode":"reauth"}`))
	c, rec := addCtx(http.MethodPost, `{"name":"a9","reauth":true}`, "")
	(&AccountHandler{}).AthenaConsoleAddStart(c)
	if rec.Code != http.StatusNotFound || len(calls) != 0 {
		t.Fatalf("reauth with its switch off must be 404 and never reach the relay: %d %v", rec.Code, calls)
	}
}

func TestAthenaReauthPassesNameAndFlagAndShowsTheMode(t *testing.T) {
	addOn(t, true)
	reauthOn(t, true)
	var calls []relayCall
	withRelay(t, fakeAddRelay(t, &calls, 202, `{"name":"a9","state":"starting","mode":"reauth","log":"x"}`))
	c, rec := addCtx(http.MethodPost, `{"name":"a9","reauth":true,"extra":"--deep"}`, "")
	(&AccountHandler{}).AthenaConsoleAddStart(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d %s", rec.Code, rec.Body.String())
	}
	if len(calls) != 1 || len(calls[0].body) != 2 || calls[0].body["name"] != "a9" || calls[0].body["reauth"] != true {
		t.Fatalf("relay must get exactly {name, reauth: true}: %+v", calls)
	}
	if d := data(t, rec); d["mode"] != "reauth" || d["log"] != nil {
		t.Fatalf("view must carry mode and nothing else extra: %v", d)
	}
}

func TestAthenaPlainAddStillSendsOnlyTheNameWithReauthOn(t *testing.T) {
	addOn(t, true)
	reauthOn(t, true)
	var calls []relayCall
	withRelay(t, fakeAddRelay(t, &calls, 202, `{"name":"a12","state":"starting"}`))
	c, _ := addCtx(http.MethodPost, `{"name":"a12"}`, "")
	(&AccountHandler{}).AthenaConsoleAddStart(c)
	if len(calls) != 1 || len(calls[0].body) != 1 || calls[0].body["name"] != "a12" {
		t.Fatalf("a plain add must be exactly {name}: %+v", calls)
	}
}
