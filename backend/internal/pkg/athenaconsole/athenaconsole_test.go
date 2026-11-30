package athenaconsole

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
	yes := []any{"ok", "redeemed", "success", float64(200)}
	no := []any{"no_credit", "http_403", "URLError", "TimeoutError", "", float64(500), nil}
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
