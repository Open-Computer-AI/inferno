package service

import (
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

// liveTakeovers maps a call hash to the takeover of its current observer.
var liveTakeovers sync.Map

// registerLiveTakeover replaces any entry for the call: a new observer (after a
// proxy disconnect) must not inherit a previous observer's closed channels. The
// replaced controller is asked to stop: two sidebands racing through the same
// handover both register, and the earlier one must not keep its upstream.
func registerLiveTakeover(callHash string) *liveTakeover {
	takeover := &liveTakeover{requested: make(chan struct{}), released: make(chan struct{})}
	if previous, loaded := liveTakeovers.Swap(callHash, takeover); loaded {
		previous.(*liveTakeover).request()
	}
	return takeover
}

func (t *liveTakeover) request() { t.requestOnce.Do(func() { close(t.requested) }) }

// release removes its entry and confirms the controller holds no upstream connection.
func (t *liveTakeover) release(callHash string) {
	liveTakeovers.CompareAndDelete(callHash, t)
	t.releaseOnce.Do(func() { close(t.released) })
}

// awaitLiveObserverRelease blocks until this process's observer of the call has
// let go, or for at most liveObserverPollInterval (the previous fixed wait).
func awaitLiveObserverRelease(callHash string) {
	value, ok := liveTakeovers.Load(callHash)
	if !ok {
		time.Sleep(liveObserverPollInterval)
		return
	}
	takeover := value.(*liveTakeover)
	takeover.request()
	timer := time.NewTimer(liveObserverPollInterval)
	defer timer.Stop()
	select {
	case <-takeover.released:
	case <-timer.C:
	}
}
