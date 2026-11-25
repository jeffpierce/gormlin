package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/introspect"
)

func registerIntrospectThinking(registry *tools.Registry, store *conversation.Store, diagnostics *diaghost.Service) {
	transcript := introspect.TranscriptReader{Store: store}
	controller := introspect.NewController(introspect.Sources{
		Live:       introspect.LiveWorkingReader{Transcript: transcript, Working: store},
		Transcript: transcript,
	})
	introspect.Register(registry, controller, func(context.Context) (diag.RetentionInfo, error) {
		if diagnostics == nil {
			return diag.RetentionInfo{}, fmt.Errorf("log diagnostics are unavailable")
		}
		state, activePath := diagnostics.CurrentLoggingState()
		if activePath == "" || state.ObservedRetentionBudgetBytes <= 0 {
			return diag.RetentionInfo{}, fmt.Errorf("active log path or retention policy is unavailable")
		}
		return diag.InspectRetention(activePath, state.ObservedRetentionBudgetBytes, effectiveLogRetentionAge(int(state.ObservedRetentionAgeDays)))
	})
}
