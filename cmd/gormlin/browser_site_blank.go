package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

const siteBlankTime = 5 * time.Second // for the blank page to arrive

// siteBlocked takes a refused page off a driven tab. The address changed before
// the refusal, so the page came from memory or a worker's cache.
func (b *browserWiring) siteBlocked(c siteCheck, d *siteDriver) {
	if c.commit == nil {
		return
	}
	b.blankDrivenPage(d, func() bool { return d.commit.Load() == c.commit && d.active() })
}

func (b *browserWiring) blankDrivenPage(d *siteDriver, still func() bool) {
	if d.headless || b.adapter == nil {
		return
	}
	refused := d.commit.Load()
	ticket := b.adapter.host.NavigateBrowser(context.Background(), d.key, "about:blank", func() error {
		if !still() {
			return errors.New("browser: the tab moved on from the refused page")
		}
		return nil
	})
	go func() {
		_, err := ticket.Wait(context.Background())
		if err == nil {
			err = d.confirmBlank(refused)
		}
		if err != nil {
			b.log.Warn("browser blocked page not replaced", "module", "browser", "receipt", true, "tab_id", d.tabID,
				"operation_id", d.operation, "cause", err.Error(), "effect", "agent_calls_on_this_page_are_refused")
			return
		}
		b.log.Info("browser blocked page replaced", "module", "browser", "receipt", true, "tab_id", d.tabID,
			"operation_id", d.operation, "effect", "page_replaced_with_blank")
	}()
}

// confirmBlank waits until the tab shows the blank page instead of the refused
// one. Asking for it proves nothing.
func (d *siteDriver) confirmBlank(refused *siteCommit) error {
	for deadline := time.Now().Add(siteBlankTime); ; time.Sleep(20 * time.Millisecond) {
		switch shown := d.commit.Load(); {
		case shown != nil && shown != refused && strings.HasPrefix(shown.url, "about:blank"):
			return nil
		case shown != refused:
			return errors.New("another page came first")
		case !d.active():
			return errors.New("the driving ended before the blank page came")
		case time.Now().After(deadline):
			return errors.New("the blank page did not come in time")
		}
	}
}
