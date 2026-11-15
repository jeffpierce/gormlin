//go:build windows || darwin

package main

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// attachTrayStatus gives the status icon (notification area or menu bar) the counts the top bar
// shows: work running and rulings waiting for the operator.
func attachTrayStatus(sh *shell.Shell, work seam.GlobalWorkReader) {
	sh.SetTrayStatusSource(func(ctx context.Context) (int, int, error) {
		counts, err := work.GlobalWorkCounts(ctx)
		if err == nil && (len(counts.Issues) != 0 || counts.Unobserved != 0) {
			err = errors.New("some work activity is unobserved")
		}
		return counts.Running, counts.Holds, err
	})
}
