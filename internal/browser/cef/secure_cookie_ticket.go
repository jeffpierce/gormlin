//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

type CookieImportObservation struct {
	Generation                     SecureGeneration
	Original, Set, Failed, Pending int
	Settled, Complete, Capped      bool
	Abandoned                      bool
	Native                         NativeOwnership
	Error                          error
	NativeError                    error
}

type CookieExportObservation struct {
	Generation                SecureGeneration
	Cookies                   []SecureCookie
	Seen, Total               int
	Settled, Complete, Capped bool
	Abandoned                 bool
	Native                    NativeOwnership
	Error                     error
	NativeError               error
}

type cookieRequest struct {
	mu                                            sync.Mutex
	id                                            uint64
	profile                                       *ProfileLease
	generation                                    SecureGeneration
	results                                       []int8
	cookies                                       []SecureCookie
	original, pending, total                      int
	importing, capped, invalid, settled, complete bool
	resultReady, effectSettled                    bool
	rootReleased                                  bool
	abandoned                                     bool
	ready, readySettled                           bool
	native                                        NativeOwnership
	err                                           error
	nativeError                                   error
	dispatch                                      *DispatchTicket
	changed                                       chan struct{}
}

type CookieImportTicket struct{ request *cookieRequest }
type CookieExportTicket struct{ request *cookieRequest }

var cookieRequestID atomic.Uint64
var cookieRequestsMu sync.Mutex
var cookieRequests = map[uint64]*cookieRequest{}

func findCookieRequest(id uint64) *cookieRequest {
	cookieRequestsMu.Lock()
	defer cookieRequestsMu.Unlock()
	return cookieRequests[id]
}

func newCookieRequest(profile *ProfileLease, original int, importing bool) *cookieRequest {
	r := &cookieRequest{id: cookieRequestID.Add(1), original: original, pending: original, importing: importing,
		results: make([]int8, original), native: NativePending, changed: make(chan struct{})}
	var err error
	r.profile, err = retainCookieProfile(profile)
	if profile != nil {
		r.generation = profile.Generation()
	}
	if err != nil {
		r.err, r.settled, r.native = err, true, NativeRetired
		return r
	}
	cookieRequestsMu.Lock()
	cookieRequests[r.id] = r
	cookieRequestsMu.Unlock()
	return r
}

func (r *cookieRequest) notifyLocked() { close(r.changed); r.changed = make(chan struct{}) }
func (r *cookieRequest) maybeTransferredLocked() {
	if r.rootReleased && r.effectSettled && (r.settled || r.abandoned) && r.native != NativeRetired {
		r.native = NativeTransferred
		// The C operation independently owns its exact context/manager. Relinquish
		// this extra Go claim before publishing transfer, so its UI release can
		// be flushed before cef_shutdown rather than queued from inside it.
		if profile := r.profile; profile != nil {
			r.profile = nil
			profile.Release()
		}
	}
}
func (r *cookieRequest) fail(err error) {
	r.mu.Lock()
	if !r.settled {
		r.err, r.settled, r.complete = err, true, false
		r.effectSettled = true // fail is used only before an effect is dispatched
		r.maybeTransferredLocked()
		r.notifyLocked()
	}
	r.mu.Unlock()
}
func (r *cookieRequest) finishDispatch(err error) {
	r.mu.Lock()
	r.effectSettled = true
	if err != nil && !r.settled {
		r.err, r.settled, r.complete = err, true, false
	} else if r.resultReady && !r.settled {
		r.settled = true
	}
	r.maybeTransferredLocked()
	r.notifyLocked()
	r.mu.Unlock()
}
func (r *cookieRequest) rootReleaseSettled() {
	r.mu.Lock()
	r.rootReleased = true
	r.nativeError = nil
	r.maybeTransferredLocked()
	r.notifyLocked()
	r.mu.Unlock()
}
func (r *cookieRequest) managerReady(ok bool) {
	r.mu.Lock()
	if !r.readySettled {
		r.ready, r.readySettled = ok, true
		r.notifyLocked()
	}
	r.mu.Unlock()
}
func (r *cookieRequest) nativeReleased() {
	r.mu.Lock()
	if r.native == NativeRetired {
		r.mu.Unlock()
		return
	}
	profile := r.profile
	r.profile = nil
	if profile != nil {
		profile.Release()
	}
	r.native = NativeRetired
	r.nativeError = nil
	if !r.settled {
		r.err, r.settled = errors.New("cef: cookie callbacks released before complete result"), true
	}
	r.notifyLocked()
	r.mu.Unlock()
	cookieRequestsMu.Lock()
	delete(cookieRequests, r.id)
	cookieRequestsMu.Unlock()
}

func (t *CookieImportTicket) Observe() (CookieImportObservation, <-chan struct{}) {
	r := t.request
	r.mu.Lock()
	defer r.mu.Unlock()
	o := CookieImportObservation{Generation: r.generation, Original: r.original, Pending: r.pending,
		Settled: r.settled, Complete: r.complete, Capped: r.capped, Native: r.native, Error: r.err}
	o.NativeError = r.nativeError
	o.Abandoned = r.abandoned
	if r.abandoned {
		o.Complete = false
		o.Error = errors.New("cef: cookie publication abandoned; native ownership retained")
	}
	for _, result := range r.results {
		if result == 1 {
			o.Set++
		}
		if result == -1 {
			o.Failed++
		}
	}
	return o, r.changed
}
func (t *CookieExportTicket) Observe() (CookieExportObservation, <-chan struct{}) {
	r := t.request
	r.mu.Lock()
	defer r.mu.Unlock()
	o := CookieExportObservation{Generation: r.generation, Seen: len(r.cookies), Total: r.total,
		Settled: r.settled, Complete: r.complete, Capped: r.capped, Native: r.native, Error: r.err}
	o.NativeError = r.nativeError
	o.Abandoned = r.abandoned
	if r.abandoned {
		o.Complete = false
		o.Error = errors.New("cef: cookie publication abandoned; native ownership retained")
	}
	if o.Complete {
		o.Cookies = append([]SecureCookie(nil), r.cookies...)
	}
	return o, r.changed
}
func (t *CookieImportTicket) Wait(ctx context.Context) (CookieImportObservation, error) {
	for {
		o, changed := t.Observe()
		if o.Settled {
			return o, o.Error
		}
		select {
		case <-ctx.Done():
			return o, ctx.Err()
		case <-changed:
		}
	}
}
func (t *CookieExportTicket) Wait(ctx context.Context) (CookieExportObservation, error) {
	for {
		o, changed := t.Observe()
		if o.Settled {
			return o, o.Error
		}
		select {
		case <-ctx.Done():
			return o, ctx.Err()
		case <-changed:
		}
	}
}
func (t *CookieImportTicket) Dispatch() *DispatchTicket {
	t.request.mu.Lock()
	defer t.request.mu.Unlock()
	return t.request.dispatch
}
func (t *CookieExportTicket) Dispatch() *DispatchTicket {
	t.request.mu.Lock()
	defer t.request.mu.Unlock()
	return t.request.dispatch
}

// Explicit application policy fence, not waiter cancellation or native release.
// Late callbacks remain owned and observed but can never authorize jar writes.
func (r *cookieRequest) abandonPublication() {
	r.mu.Lock()
	r.abandoned = true
	r.maybeTransferredLocked()
	r.notifyLocked()
	r.mu.Unlock()
}
func (t *CookieImportTicket) AbandonPublication() { t.request.abandonPublication() }
func (t *CookieExportTicket) AbandonPublication() { t.request.abandonPublication() }
