package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

// liveTestQueueDialer hands out one upstream connection per dial, in order.
type liveTestQueueDialer struct {
	mu    sync.Mutex
	conns []*liveTestFrameConn
	dials int
}

func (d *liveTestQueueDialer) Dial(context.Context, string, http.Header, string) (openAIWSClientConn, int, http.Header, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	conn := d.conns[d.dials]
	d.dials++
	return conn, http.StatusSwitchingProtocols, nil, nil
}

// TestProxyLiveSidebandNewerConnectionReplacesStaleProxy reproduces the 2026-10-26 reconnect storm: a client's
// sideband dies without a close frame, so the gateway still holds its proxy; the client's reconnect must take the
// call over (old upstream closed, new one forwarding) instead of being refused with 1011 on every attempt.
func TestProxyLiveSidebandNewerConnectionReplacesStaleProxy(t *testing.T) {
	account := &Account{
		ID: 11, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 2,
		Credentials: map[string]any{"access_token": "test-access-token", "chatgpt_account_id": "acct_test"},
	}
	record := &LiveCallRecord{
		CallID: "call_takeover", CallHash: hashLiveCallID("call_takeover"), AccountID: account.ID,
		APIKeyID: 22, UserID: 33, LeaseID: "lease-1", CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(time.Minute), Controller: LiveControllerPending,
	}
	cipher := newLiveAttestationCipher(&config.Config{JWT: config.JWTConfig{Secret: "live-sideband-test-secret"}})
	var err error
	record.AttestationCiphertext, err = cipher.Encrypt(`{"v":1,"s":0,"t":"v1.sideband"}`)
	require.NoError(t, err)
	store := &liveTestStore{}
	require.NoError(t, store.SaveLiveCall(context.Background(), record, time.Hour))
	first, second := newLiveTestFrameConn(), newLiveTestFrameConn()
	dialer := &liveTestQueueDialer{conns: []*liveTestFrameConn{first, second}}
	svc := &OpenAIGatewayService{
		accountRepo: &liveTestAccountRepo{account: account}, cache: store,
		openaiWSPassthroughDialer: dialer, liveAttestationCipher: cipher,
	}
	// One result channel per connection, keyed by the client's X-Conn header.
	results := map[string]chan error{"stale": make(chan error, 1), "fresh": make(chan error, 1)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := results[r.Header.Get("X-Conn")]
		downstream, err := coderws.Accept(w, r, nil)
		if err != nil {
			result <- err
			return
		}
		defer func() { _ = downstream.CloseNow() }()
		result <- svc.ProxyLiveSideband(r.Context(), record, downstream)
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// First client connects, proves the proxy works, then goes silent (its socket is never closed).
	stale, _, err := coderws.Dial(ctx, wsURL, &coderws.DialOptions{HTTPHeader: http.Header{"X-Conn": {"stale"}}})
	require.NoError(t, err)
	defer func() { _ = stale.CloseNow() }()
	require.NoError(t, stale.Write(ctx, coderws.MessageText, []byte(`{"type":"one"}`)))
	require.JSONEq(t, `{"type":"one"}`, string((<-first.writes).payload))

	// The same call's client reconnects.
	fresh, _, err := coderws.Dial(ctx, wsURL, &coderws.DialOptions{HTTPHeader: http.Header{"X-Conn": {"fresh"}}})
	require.NoError(t, err)
	defer func() { _ = fresh.CloseNow() }()

	select {
	case err := <-results["stale"]:
		require.ErrorIs(t, err, ErrLiveControllerChanged)
	case err := <-results["fresh"]:
		t.Fatalf("reconnect was refused (the storm): %v", err)
	case <-ctx.Done():
		t.Fatal("stale proxy was not replaced")
	}
	select {
	case <-first.closed:
	case <-ctx.Done():
		t.Fatal("stale proxy's upstream was not closed")
	}
	require.NoError(t, fresh.Write(ctx, coderws.MessageText, []byte(`{"type":"two"}`)))
	select {
	case frame := <-second.writes:
		require.JSONEq(t, `{"type":"two"}`, string(frame.payload))
	case err := <-results["fresh"]:
		t.Fatalf("new sideband ended: %v", err)
	case <-ctx.Done():
		t.Fatal("new sideband did not forward")
	}
	second.reads <- liveTestFrame{messageType: coderws.MessageText, payload: []byte(`{"type":"server"}`)}
	_, payload, err := fresh.Read(ctx)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"server"}`, string(payload))
	controller, err := store.GetLiveController(context.Background(), record.CallHash)
	require.NoError(t, err)
	require.Equal(t, LiveControllerProxy, controller)

	second.reads <- liveTestFrame{err: coderws.CloseError{Code: coderws.StatusNormalClosure}}
	require.ErrorIs(t, <-results["fresh"], ErrLiveCallNotFound)
}
