package main

import "context"

// A work-fence cancellation ends producer admission, not native ownership.
// Every later new effect uses this canceled context; an already-claimed ticket
// may still be joined as settlement without blocking the pre-close barrier.
func (b *browserWiring) beginOrdinaryDriver(ctx context.Context) (context.Context, func(), error) {
	work, finish, err := b.beginOrdinaryWork(ctx)
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(work, finish)
	finishBody := b.retainBrowserSettlement()
	return b.ordinaryEffectContext(work), func() { stop(); finish(); finishBody() }, nil
}
