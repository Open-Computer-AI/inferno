package service

import (
	"context"
	"errors"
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
	if d.dials >= len(d.conns) {
		// An observer started at test teardown (the server cancels the last proxy).
		return nil, 0, nil, errors.New("no more test upstreams")
	}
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

// liveTakeoverRig is one live call behind an httptest sideband endpoint; each client names its connection in X-Conn.
type liveTakeoverRig struct {
	svc     *OpenAIGatewayService
	store   *liveTestStore
	record  *LiveCallRecord
	dialer  *liveTestQueueDialer
	url     string
	mu      sync.Mutex
	results map[string]chan error
}

func newLiveTakeoverRig(t *testing.T, callID string, upstreams ...*liveTestFrameConn) *liveTakeoverRig {
	account := &Account{
		ID: 11, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 2,
		Credentials: map[string]any{"access_token": "test-access-token", "chatgpt_account_id": "acct_test"},
	}
	record := &LiveCallRecord{
		CallID: callID, CallHash: hashLiveCallID(callID), AccountID: account.ID, APIKeyID: 22, UserID: 33,
		LeaseID: "lease-1", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute), Controller: LiveControllerPending,
	}
	cipher := newLiveAttestationCipher(&config.Config{JWT: config.JWTConfig{Secret: "live-sideband-test-secret"}})
	var err error
	record.AttestationCiphertext, err = cipher.Encrypt(`{"v":1,"s":0,"t":"v1.sideband"}`)
	require.NoError(t, err)
	rig := &liveTakeoverRig{store: &liveTestStore{}, record: record, results: map[string]chan error{}}
	require.NoError(t, rig.store.SaveLiveCall(context.Background(), record, time.Hour))
	rig.dialer = &liveTestQueueDialer{conns: upstreams}
	rig.svc = &OpenAIGatewayService{
		accountRepo: &liveTestAccountRepo{account: account}, cache: rig.store,
		openaiWSPassthroughDialer: rig.dialer, liveAttestationCipher: cipher,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := rig.result(r.Header.Get("X-Conn"))
		downstream, err := coderws.Accept(w, r, nil)
		if err != nil {
			result <- err
			return
		}
		defer func() { _ = downstream.CloseNow() }()
		result <- rig.svc.ProxyLiveSideband(r.Context(), record, downstream)
	}))
	t.Cleanup(server.Close)
	rig.url = "ws" + strings.TrimPrefix(server.URL, "http")
	return rig
}

func (r *liveTakeoverRig) result(name string) chan error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.results[name] == nil {
		r.results[name] = make(chan error, 1)
	}
	return r.results[name]
}

func (r *liveTakeoverRig) dial(t *testing.T, ctx context.Context, name string) *coderws.Conn {
	conn, _, err := coderws.Dial(ctx, r.url, &coderws.DialOptions{HTTPHeader: http.Header{"X-Conn": {name}}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func liveUpstreamOpen(conn *liveTestFrameConn) bool {
	select {
	case <-conn.closed:
		return false
	default:
		return true
	}
}

// Review finding 1: two sidebands racing through the same slow handover both dialed and the earlier one kept its
// upstream. The later registration must stop the earlier proxy, leaving exactly one upstream open.
func TestProxyLiveSidebandRacingReconnectsLeaveOneUpstream(t *testing.T) {
	b, c := newLiveTestFrameConn(), newLiveTestFrameConn()
	rig := newLiveTakeoverRig(t, "call_race", b, c)
	rig.store.record.Controller = LiveControllerObserver
	observer := registerLiveTakeover(rig.record.CallHash)
	go func() {
		<-observer.requested
		time.Sleep(100 * time.Millisecond) // an observer that is slow to let go
		observer.release(rig.record.CallHash)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rig.dial(t, ctx, "b")
	time.Sleep(20 * time.Millisecond)
	rig.dial(t, ctx, "c")

	var ended error
	select {
	case ended = <-rig.result("b"):
	case ended = <-rig.result("c"):
	case <-ctx.Done():
		t.Fatal("neither racing proxy was stopped")
	}
	require.ErrorIs(t, ended, ErrLiveControllerChanged)
	require.Eventually(t, func() bool { return liveUpstreamOpen(b) != liveUpstreamOpen(c) }, time.Second, 10*time.Millisecond,
		"exactly one upstream must stay open")
	time.Sleep(300 * time.Millisecond)
	require.True(t, liveUpstreamOpen(b) != liveUpstreamOpen(c), "exactly one upstream must stay open")
}

// A newer proxy in another gateway instance is visible only as a different owner in the store.
func TestProxyLiveSidebandStopsWhenAnotherInstanceOwnsTheCall(t *testing.T) {
	previous := liveProxyOwnerCheckInterval.Swap(int64(50 * time.Millisecond))
	t.Cleanup(func() { liveProxyOwnerCheckInterval.Store(previous) })
	upstream := newLiveTestFrameConn()
	rig := newLiveTakeoverRig(t, "call_other_instance", upstream)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := rig.dial(t, ctx, "a")
	require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(`{"type":"one"}`)))
	<-upstream.writes
	claimed, err := rig.store.ClaimLiveController(ctx, rig.record.CallHash, LiveControllerProxy, "proxy-on-another-instance")
	require.NoError(t, err)
	require.True(t, claimed)
	select {
	case err := <-rig.result("a"):
		require.ErrorIs(t, err, ErrLiveControllerChanged)
	case <-ctx.Done():
		t.Fatal("proxy kept running after another instance took the call")
	}
	require.Eventually(t, func() bool { return !liveUpstreamOpen(upstream) }, time.Second, 10*time.Millisecond)
	controller, err := rig.store.GetLiveController(ctx, rig.record.CallHash)
	require.NoError(t, err)
	require.Equal(t, LiveControllerProxy, controller, "the replaced proxy must not release the new owner's claim")
}
