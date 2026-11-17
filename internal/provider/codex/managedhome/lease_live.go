package managedhome

import "sync"

// A Codex process kept between turns holds its home's exclusive lock for its
// whole life. Route preparation of that same home in this process then has
// nothing to initialize or reconcile: the live lease already validated the
// home and owns its marker. This registry lets preparation see that lease
// instead of failing on the held lock.
var liveLeases = struct {
	sync.Mutex
	count map[string]int
}{count: map[string]int{}}

func liveLeaseKey(h *Home) string {
	if h == nil || h.manager == nil {
		return ""
	}
	return h.manager.root + "\x00" + h.storageID()
}

func noteLeaseOpened(l *Lease) {
	key := liveLeaseKey(l.home)
	if key == "" {
		return
	}
	liveLeases.Lock()
	liveLeases.count[key]++
	liveLeases.Unlock()
	l.registered = true
}

// noteLeaseClosedLocked runs with l.mu held, once, when the lease closes.
func noteLeaseClosedLocked(l *Lease) {
	if !l.registered {
		return
	}
	l.registered = false
	key := liveLeaseKey(l.home)
	liveLeases.Lock()
	if liveLeases.count[key] <= 1 {
		delete(liveLeases.count, key)
	} else {
		liveLeases.count[key]--
	}
	liveLeases.Unlock()
}

// prepareUnderLiveLease prepares a home whose lock a live lease of this
// process holds: the manifest is read again and the directory observed, and
// nothing is initialized or reconciled.
func (m *Manager) prepareUnderLiveLease(home *Home) (*Home, error) {
	if err := home.checkManifest(); err != nil {
		return nil, err
	}
	directory, err := observeHomeDirectory(home.path)
	if err != nil {
		return nil, resourceCause("home_directory_identity_unavailable", err)
	}
	home.directory = directory
	m.logState("prepared_under_live_lease", home, "", 0)
	return home, nil
}

func leaseLiveInProcess(h *Home) bool {
	key := liveLeaseKey(h)
	if key == "" {
		return false
	}
	liveLeases.Lock()
	defer liveLeases.Unlock()
	return liveLeases.count[key] > 0
}
