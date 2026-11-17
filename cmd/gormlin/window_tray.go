//go:build windows || darwin

package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// attachTrayStatus gives the status icon (notification area or menu bar) the counts the top bar
// shows: work running and rulings waiting for the operator. It reads them again when the owners
// report the work changed, on the same topics the top bar follows (and Palace index runs, which
// it counts).
func attachTrayStatus(lifetime context.Context, sh *shell.Shell, work seam.GlobalWorkReader, hub *statewatch.Hub) {
	sh.SetTrayStatusSource(func(ctx context.Context) (int, int, error) {
		// A reader that could not be consulted leaves its work out of the
		// count; the observed work is still shown, as it is in the top bar.
		counts, err := work.GlobalWorkCounts(ctx)
		return counts.Running, counts.Holds, err
	})
	changes := hub.Subscribe(seam.StateTopicGlobalWork, seam.StateTopicPalaceIndex)
	go func() {
		defer changes.Close()
		for {
			select {
			case <-lifetime.Done():
				return
			case <-changes.C():
				sh.TrayStatusChanged()
			}
		}
	}()
}
