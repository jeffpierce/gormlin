// Package systemproxy tells whether the operating system names a proxy for
// Chromium to use. With one, the proxy picks the address of each connection,
// so an agent with site rules may not drive a visible tab (cmd/gormlin
// browser_site_relay_profile.go).
package systemproxy

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// answerLife keeps an answer while an agent goes from tab to tab. Looking for
// a proxy on the network can take seconds.
const answerLife = 30 * time.Second

type answer struct {
	done    chan struct{}
	proxy   string
	err     error
	expires time.Time
}

var (
	mu   sync.Mutex
	last *answer
)

// Configured names the kind of proxy the system has: "fixed", "script" or
// "network" (found by automatic detection), or "" for none.
func Configured(ctx context.Context) (string, error) {
	mu.Lock()
	a := last
	if a != nil {
		select {
		case <-a.done:
			if a.err != nil || time.Now().After(a.expires) {
				a = nil
			}
		default: // still looking
		}
	}
	if a == nil {
		a = &answer{done: make(chan struct{})}
		last = a
		go func() {
			a.proxy, a.err = configured()
			a.expires = time.Now().Add(answerLife)
			close(a.done)
		}()
	}
	mu.Unlock()
	select {
	case <-a.done:
		return a.proxy, a.err
	case <-ctx.Done():
		return "", fmt.Errorf("the system's proxy settings were not read in time: %w", ctx.Err())
	}
}
