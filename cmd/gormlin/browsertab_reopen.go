package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (b *browserWiring) reopenClosedTab(ctx context.Context) error {
	b.mu.Lock()
	if err := b.admitOrdinaryMutationLocked(ctx); err != nil {
		b.mu.Unlock()
		return err
	}
	if len(b.closedTabs) == 0 {
		b.mu.Unlock()
		return fmt.Errorf("no closed browser tab")
	}
	if b.closedTabs[0].reopenAttempt != "" {
		b.mu.Unlock()
		return fmt.Errorf("the most recent closed page has a retained reopen attempt still pending")
	}
	b.closedTabs[0].reopenAttempt = seam.NewOpaqueID()
	closed := b.closedTabs[0]
	b.mu.Unlock()
	// Keep this ordered entry until acceptance. A close/restart during an
	// uncertain waiter must not drop the only replay-safe snapshot.
	url, _, _ := closed.replayTarget(b.configuredHomepage())
	if closed.Secure {
		b.returnClosedTab(closed)
		return fmt.Errorf("secure pages cannot be reopened")
	}
	if attempted, err := b.reuseUntouchedHome(ctx, closed, url); attempted {
		var pending *tabReusePendingError
		if err != nil && !errors.As(err, &pending) {
			b.returnClosedTab(closed)
		}
		return err
	}
	tabID, err := b.createTabWith(ctx, url, closed.Pinned, tabCreateOptions{})
	if err != nil {
		var pending *tabCreationPendingError
		if errors.As(err, &pending) {
			b.startBrowserSettlement(func() {
				<-pending.operation.done
				if pending.operation.navigationAccepted {
					b.consumeClosedTab(closed)
				} else {
					b.returnClosedTab(closed)
				}
				if pending.operation.err == nil && closed.reopenSlot > 0 {
					b.restoreTabSlot(ctx, tabID, closed.reopenSlot-1)
				}
			})
			return err
		}
		var settled *tabCreationResultError
		if errors.As(err, &settled) && settled.operation.navigationAccepted {
			b.consumeClosedTab(closed)
		} else {
			b.returnClosedTab(closed)
		}
		return err
	}
	b.mu.Lock()
	created := b.tabByIDLocked(tabID)
	accepted := created != nil && created.creation != nil && created.creation.navigationAccepted
	b.mu.Unlock()
	if accepted {
		b.consumeClosedTab(closed)
	} else {
		b.returnClosedTab(closed)
	}
	if closed.reopenSlot > 0 {
		b.restoreTabSlot(ctx, tabID, closed.reopenSlot-1)
	}
	return nil
}

func (b *browserWiring) returnClosedTab(closed browserTabState) {
	b.settleClosedTabAttempt(closed, false)
}
func (b *browserWiring) consumeClosedTab(closed browserTabState) {
	b.settleClosedTabAttempt(closed, true)
}
func (b *browserWiring) settleClosedTabAttempt(closed browserTabState, accepted bool) {
	b.mu.Lock()
	for i := range b.closedTabs {
		if closed.reopenAttempt != "" && b.closedTabs[i].reopenAttempt == closed.reopenAttempt {
			if accepted {
				b.closedTabs = append(b.closedTabs[:i], b.closedTabs[i+1:]...)
			} else {
				b.closedTabs[i].reopenAttempt = ""
			}
			break
		}
	}
	b.mu.Unlock()
	b.log.Info("browser ordered reopen snapshot settled", "module", "browser", "receipt", true,
		"reopen_attempt", closed.reopenAttempt, "closed_tab_id", closed.ID, "accepted", accepted)
	b.postState()
	b.saveLibrary()
}
