package main

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// App zoom belongs to trusted shell UI, independently of page input ownership.
func (b *browserWiring) ShellZoom(ctx context.Context, request bridge.ShellZoomRequest) (bridge.ShellZoomReply, error) {
	b.presentationMu.Lock()
	defer b.presentationMu.Unlock()
	b.mu.Lock()
	adapter := b.adapter
	b.mu.Unlock()
	handle, attached := b.sh.CEFShellHandle()
	if !attached || adapter == nil || adapter.host == nil {
		return bridge.ShellZoomReply{}, fmt.Errorf("native shell is unavailable")
	}
	zoomContext, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	before, err := adapter.host.ObserveZoom(zoomContext, handle)
	if err != nil {
		return bridge.ShellZoomReply{}, err
	}
	observed, outcome := before, bridge.ShellZoomObserved
	if request.Action != bridge.ShellZoomObserve {
		observed, err = adapter.host.ZoomContext(zoomContext, handle, string(request.Action), request.Level)
		outcome = bridge.ShellZoomApplied
	}
	if err != nil {
		return bridge.ShellZoomReply{}, err
	}
	b.log.Info("native app zoom readback", "module", "shell", "receipt", true,
		"source_context", "shell_app", "action", request.Action, "handle", handle,
		"old_level", before.Level, "new_level", observed.Level, "factor", observed.Factor,
		"projection_epoch", observed.Epoch)
	return shellZoomReply(request.Action, outcome, observed), nil
}

func shellZoomReply(action bridge.ShellZoomAction, outcome bridge.ShellZoomOutcome, state cef.ZoomState) bridge.ShellZoomReply {
	return bridge.ShellZoomReply{Action: action, Outcome: outcome, Level: state.Level,
		DefaultLevel: state.DefaultLevel, Factor: state.Factor,
		ProjectionEpoch: strconv.FormatUint(state.Epoch, 10)}
}
