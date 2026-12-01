package service

import (
	"context"
	"testing"
	"time"
)

func TestLiveTakeoverWithoutObserverKeepsPollWait(t *testing.T) {
	started := time.Now()
	awaitLiveTakeoverRelease(nil)
	if elapsed := time.Since(started); elapsed < liveObserverPollInterval {
		t.Fatalf("waited %s, want the poll interval %s", elapsed, liveObserverPollInterval)
	}
}

func TestLiveTakeoverHandsOverWithoutPollWait(t *testing.T) {
	takeover, _ := registerLiveTakeover("call-a")
	go func() {
		<-takeover.requested
		time.Sleep(10 * time.Millisecond) // observer closes its connection
		takeover.release("call-a")
	}()
	started := time.Now()
	proxy, previous := registerLiveTakeover("call-a")
	awaitLiveTakeoverRelease(previous)
	if elapsed := time.Since(started); elapsed >= liveObserverPollInterval {
		t.Fatalf("handover took %s, want well under %s", elapsed, liveObserverPollInterval)
	}
	if value, ok := liveTakeovers.Load("call-a"); !ok || value.(*liveTakeover) != proxy {
		t.Fatal("the released observer's exit removed the proxy's takeover")
	}
	proxy.release("call-a")
}

func TestLiveTakeoverOldObserverCannotRemoveNewOne(t *testing.T) {
	old, _ := registerLiveTakeover("call-b")
	fresh, _ := registerLiveTakeover("call-b")
	old.release("call-b")
	value, ok := liveTakeovers.Load("call-b")
	if !ok || value.(*liveTakeover) != fresh {
		t.Fatal("an old observer's release removed the new observer's takeover")
	}
	fresh.release("call-b")
}

// The takeover map follows the store's claim order: only a controller that claimed later asks an earlier one to stop
// (an observer that claimed first but registered last used to stop the proxy that owned the call, orphaning it).
func TestClaimLiveTakeoverRequestsOnlyEarlierClaimers(t *testing.T) {
	store := &liveTestStore{}
	record := &LiveCallRecord{CallID: "call-order", CallHash: hashLiveCallID("call-order"), Controller: LiveControllerPending}
	if err := store.SaveLiveCall(context.Background(), record, time.Hour); err != nil {
		t.Fatal(err)
	}
	observer, previous, claimed, err := claimLiveTakeover(context.Background(), store, record.CallHash, LiveControllerObserver, "observer-1")
	if err != nil || !claimed || previous != nil {
		t.Fatalf("observer claim: claimed=%v previous=%v err=%v", claimed, previous, err)
	}
	proxy, previous, claimed, err := claimLiveTakeover(context.Background(), store, record.CallHash, LiveControllerProxy, "proxy-1")
	if err != nil || !claimed || previous != observer {
		t.Fatalf("proxy claim: claimed=%v replaced observer=%v err=%v", claimed, previous == observer, err)
	}
	// A second observer cannot claim a call a proxy holds, so it registers nothing and stops no one.
	late, _, claimed, err := claimLiveTakeover(context.Background(), store, record.CallHash, LiveControllerObserver, "observer-2")
	if err != nil || claimed || late != nil {
		t.Fatalf("late observer: claimed=%v err=%v", claimed, err)
	}
	select {
	case <-observer.requested:
	default:
		t.Fatal("the earlier observer was not asked to stop")
	}
	select {
	case <-proxy.requested:
		t.Fatal("the owning proxy was asked to stop")
	default:
	}
	observer.release(record.CallHash)
	proxy.release(record.CallHash)
}
