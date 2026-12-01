package athenaconsole

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestSlot(t *testing.T) {
	cases := map[any]int{"a0": 0, "a8": 8, "a123": 123}
	for in, want := range cases {
		got, ok := Slot(map[string]any{"athena_slot": in})
		if !ok || got != want {
			t.Fatalf("Slot(%v) = %d, %v", in, got, ok)
		}
	}
	for _, bad := range []any{nil, "", "b1", "a", "a1x", "../a1", "a1234", 3} {
		if _, ok := Slot(map[string]any{"athena_slot": bad}); ok {
			t.Fatalf("Slot(%v) accepted", bad)
		}
	}
	if _, ok := Slot(nil); ok {
		t.Fatal("nil extra accepted")
	}
}

func TestResetApplied(t *testing.T) {
	yes := []any{"ok", "redeemed", "success", float64(200), "200", "204"}
	// Every name the token authority returns for a failed request is a Python exception class (type(error).__name__ for
	// OSError / ValueError), so it starts with a capital: RemoteDisconnected (connection dropped mid-consume), InvalidURL,
	// ConnectionResetError ... none of them is a redeemed reset.
	no := []any{"no_credit", "http_403", "URLError", "TimeoutError", "", float64(500), nil, "429", "500", " 401 ",
		"RemoteDisconnected", "InvalidURL", "ConnectionResetError", "gaierror"}
	for _, v := range yes {
		if !ResetApplied(map[string]any{"result": v}) {
			t.Fatalf("%v should count as applied", v)
		}
	}
	for _, v := range no {
		if ResetApplied(map[string]any{"result": v}) {
			t.Fatalf("%v should not count as applied", v)
		}
	}
}

func TestClientSendsKeyAndOnlyTheBoolean(t *testing.T) {
	var gotKey, gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey, gotPath = r.Header.Get("x-console-key"), r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		if r.URL.Path == "/account/1/rotation" && gotBody["in_rotation"] == true {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"refused":"new account awaiting account_tool check"}`))
			return
		}
		_, _ = w.Write([]byte(`{"accounts":[{"account":0,"weekly_resets":2},{"account":1,"weekly_resets":0}]}`))
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL, Key: "k", HTTP: srv.Client()}

	a, err := c.Account(context.Background(), 0)
	if err != nil || Int(a, "weekly_resets") != 2 || gotKey != "k" {
		t.Fatalf("Account: %v %v key=%q", a, err, gotKey)
	}
	if _, err := c.Account(context.Background(), 7); err == nil {
		t.Fatal("unknown account must fail")
	}
	_, err = c.SetRotation(context.Background(), 1, true)
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusConflict || gotPath != "/account/1/rotation" {
		t.Fatalf("SetRotation: %v path=%s", err, gotPath)
	}
	if se.Error() != "token service refused: new account awaiting account_tool check" {
		t.Fatalf("message: %s", se.Error())
	}
	if len(gotBody) != 1 || gotBody["in_rotation"] != true {
		t.Fatalf("body: %v", gotBody)
	}
}

// A key file that appears (or changes) after start is picked up without a restart; a missing one is not cached.
func TestFromEnvRetriesAndPicksUpARotatedKey(t *testing.T) {
	dir := t.TempDir()
	key := dir + "/k"
	t.Setenv("ATHENA_CONSOLE_RELAY_URL", "http://relay.test/")
	t.Setenv("ATHENA_CONSOLE_RELAY_KEY_FILE", key)
	if !Configured() || FromEnv() != nil {
		t.Fatal("no key file yet: configured, but no client")
	}
	if err := os.WriteFile(key, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := FromEnv()
	if c == nil || c.Key != "one" || c.URL != "http://relay.test" {
		t.Fatalf("key file appeared: client %+v", c)
	}
	if err := os.WriteFile(key, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c = FromEnv(); c == nil || c.Key != "second" {
		t.Fatalf("rotated key not picked up: %+v", c)
	}
	// Same length, rewritten at once (same size, possibly the same mtime): still picked up.
	if err := os.WriteFile(key, []byte("third!"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c = FromEnv(); c == nil || c.Key != "third!" {
		t.Fatalf("same-length rotation missed: %+v", c)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if FromEnv() != nil {
		t.Fatal("a key file that went away must fail closed")
	}
	t.Setenv("ATHENA_CONSOLE_RELAY_URL", "")
	if Configured() || FromEnv() != nil {
		t.Fatal("unset URL = not a console")
	}
}
