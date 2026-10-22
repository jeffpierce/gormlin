package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/shell"
)

func shellFocusObservation(sh *shell.Shell) bridge.ShellFocusObservationHandler {
	return func(ctx context.Context, dom bridge.ShellFocusDOMObservation) (bridge.ShellFocusNativeObservation, error) {
		snapshot, err := sh.ReadFocusSnapshot(ctx)
		if err != nil {
			return bridge.ShellFocusNativeObservation{Readback: "failed", Foreground: "unknown",
				FocusedWindow: "unknown", ContentFocused: "unknown", ShellViewFocused: "unknown"}, err
		}
		if dom.DocumentFocus && dom.ActiveElement == "composer" {
			sh.ArmCEFIngressTrace(ctx, dom.ObservationID, snapshot)
		}
		return bridge.ShellFocusNativeObservation{Readback: snapshot.Readback, Foreground: snapshot.Foreground,
			FocusedWindow: snapshot.FocusedWindow, ContentFocused: snapshot.ContentFocused,
			ShellViewFocused: snapshot.ShellViewFocused}, nil
	}
}

func shellFocusDebugEnabled(authority *config.Authority) func() bool {
	return func() bool {
		current := authority.Current().Config
		for _, module := range current.DebugModules {
			if module == "shell" || module == "all" && current.LoggingLevel == "debug" {
				return true
			}
		}
		return false
	}
}
