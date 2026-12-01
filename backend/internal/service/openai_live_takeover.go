package service

import (
	"context"
	"sync"
	"time"
)

// liveTakeover lets a sideband proxy take a call over from the observer, or an
// older proxy, running in this process without waiting a full poll interval:
// the new proxy requests it, the old controller aborts its dial or closes its
// connection and confirms. A controller in another gateway instance is not
// registered here, so the proxy keeps the poll-interval wait for it.
type liveTakeover struct {
	requested   chan struct{}
	released    chan struct{}
	requestOnce sync.Once
	releaseOnce sync.Once
}

// liveTakeovers maps a call hash to the takeover of its current controller.
var liveTakeovers sync.Map

// liveControllerClaims makes a store claim and its registration here one step, so
// the map's order is the store's claim order: a controller is only ever asked to
// stop by one that claimed the call after it.
var liveControllerClaims sync.Mutex

// claimLiveTakeover claims the call's controller in the store and, when claimed,
// registers this controller in the same step. It returns the replaced controller
// in this process (already asked to stop), if any.
func claimLiveTakeover(
	ctx context.Context,
	store LiveCallStore,
	callHash, controller, owner string,
) (takeover, previous *liveTakeover, claimed bool, err error) {
	liveControllerClaims.Lock()
	defer liveControllerClaims.Unlock()
	claimed, err = store.ClaimLiveController(ctx, callHash, controller, owner)
	if err != nil || !claimed {
		return nil, nil, claimed, err
	}
	takeover, previous = registerLiveTakeover(callHash)
	return takeover, previous, true, nil
}

// registerLiveTakeover replaces any entry for the call: a new observer (after a
// proxy disconnect) must not inherit a previous observer's closed channels. The
// replaced controller is asked to stop and returned.
func registerLiveTakeover(callHash string) (*liveTakeover, *liveTakeover) {
	takeover := &liveTakeover{requested: make(chan struct{}), released: make(chan struct{})}
	value, loaded := liveTakeovers.Swap(callHash, takeover)
	if !loaded {
		return takeover, nil
	}
	previous := value.(*liveTakeover)
	previous.request()
	return takeover, previous
}

func (t *liveTakeover) request() { t.requestOnce.Do(func() { close(t.requested) }) }

// release removes its entry and confirms the controller holds no upstream connection.
func (t *liveTakeover) release(callHash string) {
	liveTakeovers.CompareAndDelete(callHash, t)
	t.releaseOnce.Do(func() { close(t.released) })
}

// awaitLiveTakeoverRelease blocks until the replaced controller in this process
// has let go, or for at most liveObserverPollInterval (the previous fixed wait,
// kept for a controller in another instance, which has no entry here).
func awaitLiveTakeoverRelease(previous *liveTakeover) {
	if previous == nil {
		time.Sleep(liveObserverPollInterval)
		return
	}
	timer := time.NewTimer(liveObserverPollInterval)
	defer timer.Stop()
	select {
	case <-previous.released:
	case <-timer.C:
	}
}
