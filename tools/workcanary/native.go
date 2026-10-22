package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/continuationpolicy"
	"github.com/jeffpierce/gormlin/internal/outcome"
	provanthropic "github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/recoverypolicy"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	workcanaryAnthropicMaxTokens = 4096
	workcanaryClaudeCodeSystem   = "You are Claude Code, Anthropic's official CLI for Claude."
)

type anthropicRequestCodec struct{}

func (anthropicRequestCodec) EncodeBody(req seam.DispatchRequest) ([]byte, error) {
	turns := provanthropic.TurnsFromTranscript(req.History)
	turns = append(turns, provanthropic.TurnsFromCanonical(req.Command.Input)...)
	return provanthropic.BuildAPIRequest(provanthropic.RequestInput{
		Model: req.Binding.VendorModelID, MaxTokens: workcanaryAnthropicMaxTokens,
		Messages: turns, System: workcanaryClaudeCodeSystem, Tools: nil, Stream: req.Command.Stream,
	})
}

type classifier struct{}

func (classifier) Classify(ctx context.Context, ev seam.ClassificationEvidence) seam.TypedError {
	return outcome.Classify(ctx, ev)
}
func (classifier) DecideContinuation(ctx context.Context, ev seam.ContinuationEvidence) (seam.ContinuationDecision, *seam.TypedError) {
	return continuationpolicy.Decide(ctx, ev)
}
func (classifier) ClassifyRecovery(ctx context.Context, ev seam.RecoveryEvidence) seam.RecoveryAttemptView {
	return recoverypolicy.Classify(ctx, ev)
}
func (classifier) ClassifyAdoption(ctx context.Context, ev seam.RecoveryAdoptionEvidence) *seam.TypedError {
	return recoverypolicy.ClassifyAdoption(ctx, ev)
}
func (classifier) ClassifyRecoveryStop(ctx context.Context, ev seam.RecoveryEvidence) *seam.TypedError {
	return recoverypolicy.ClassifyStop(ctx, ev)
}

var _ provanthropic.RequestCodec = anthropicRequestCodec{}
var _ seam.OutcomeClassifier = classifier{}
var _ seam.ContinuationClassifier = classifier{}
var _ seam.RecoveryClassifier = classifier{}
var _ seam.RecoveryAdoptionClassifier = classifier{}
var _ seam.RecoveryStopClassifier = classifier{}

type sink struct {
	accepted, events, results, errors int
	terminal                          chan seam.OpaqueID
}

func (s *sink) Emit(seam.StreamEvent) error  { s.events++; return nil }
func (s *sink) Accepted(seam.Accepted) error { s.accepted++; return nil }
func (s *sink) Result(ev seam.Result) error {
	s.results++
	if s.terminal != nil {
		s.terminal <- ev.OperationID
	}
	return nil
}
func (s *sink) Error(ev seam.ErrorEvent) error {
	s.errors++
	if s.terminal != nil {
		s.terminal <- ev.OperationID
	}
	return nil
}

func bindingIntent(snapshot config.Snapshot) (seam.WorkBindingIntent, seam.BindingCoordinate, error) {
	if snapshot.Config.Providers == nil {
		return seam.WorkBindingIntent{}, seam.BindingCoordinate{}, errors.New("normalized provider state is missing")
	}
	d := snapshot.Config.Providers.Desired
	var selected providerconfig.Binding
	selectedCount := 0
	for _, b := range d.Bindings {
		if b.Enabled && b.Mode == seam.ExecutionModeNativeAgent {
			for _, route := range d.Routes {
				if route.ID == b.RouteID && route.Enabled && route.TypeID == "RT-OPENAI-SUBSCRIPTION-APPSERVER" {
					selected, selectedCount = b, selectedCount+1
				}
			}
		}
	}
	if selectedCount != 1 {
		return seam.WorkBindingIntent{}, seam.BindingCoordinate{}, fmt.Errorf("expected exactly one enabled native-agent Codex binding, found %d", selectedCount)
	}
	var route providerconfig.Route
	var account providerconfig.Account
	var cred providerconfig.CredentialReference
	var lane providerconfig.BillingLane
	for _, item := range d.Routes {
		if item.ID == selected.RouteID {
			route = item
			break
		}
	}
	for _, item := range d.Accounts {
		if item.ID == route.AccountID {
			account = item
			break
		}
	}
	for _, item := range d.Credentials {
		if item.ID == route.CredentialID {
			cred = item
			break
		}
	}
	for _, item := range d.BillingLanes {
		if item.ID == selected.BillingLaneID {
			lane = item
			break
		}
	}
	if account.ID == "" || cred.ID == "" || lane.ID == "" || snapshot.Config.Providers.RouteGenerations[route.ID] <= 0 {
		return seam.WorkBindingIntent{}, seam.BindingCoordinate{}, errors.New("selected native-agent binding graph is incomplete")
	}
	coord := seam.BindingCoordinate{ModelBindingID: seam.OpaqueID(selected.ID), AccountID: seam.OpaqueID(account.ID), RouteInstanceID: seam.OpaqueID(route.ID), RouteTypeID: seam.OpaqueID(route.TypeID), VendorModelID: selected.VendorModelID, ExecutionMode: selected.Mode, RouteGeneration: snapshot.Config.Providers.RouteGenerations[route.ID]}
	return seam.WorkBindingIntent{ModelBindingID: coord.ModelBindingID, AccountID: coord.AccountID, RouteInstanceID: coord.RouteInstanceID, RouteTypeID: coord.RouteTypeID, VendorModelID: coord.VendorModelID, ExecutionMode: coord.ExecutionMode, CredentialReferenceID: seam.CredentialReferenceID(cred.ID), CredentialSourceID: seam.OpaqueID(cred.SourceID), BillingLaneID: seam.OpaqueID(lane.ID)}, coord, nil
}
