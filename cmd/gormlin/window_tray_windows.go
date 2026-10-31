//go:build windows

package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// attachTrayStatus gives the notification-area icon the counts the top bar
// shows: work running and rulings waiting for the operator.
func attachTrayStatus(sh *shell.Shell, work seam.GlobalWorkReader) {
	sh.SetTrayStatusSource(func(ctx context.Context) (int, int, error) {
		counts, err := work.GlobalWorkCounts(ctx)
		return counts.Running, counts.Holds, err
	})
}
