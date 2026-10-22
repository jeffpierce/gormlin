package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
	"path/filepath"
	"reflect"
)

func replayDecision(ctx context.Context, p *profile, producer *conversation.WorkProducer, intent seam.WorkBindingIntent, coord seam.BindingCoordinate, cmd seam.WorkDispatchCommand, expected seam.Accepted) (bool, error) {
	auth, err := newMessageAuthority(p, intent, coord, false)
	if err != nil {
		return false, err
	}
	defer auth.Close()
	admission, err := p.store.NewWorkDispatch(producer, p.endpoint, cmd)
	if err != nil {
		return false, err
	}
	s := &sink{}
	result, err := auth.SendWork(ctx, admission, s)
	if err != nil {
		return false, err
	}
	if !result.Replayed || result.Accepted.State != seam.AcceptanceRejected || !reflect.DeepEqual(result.Accepted, expected) || s.accepted != 0 || s.events != 0 || s.results != 0 || s.errors != 0 {
		return false, errors.New("decision exact replay emitted effects or changed the refusal")
	}
	return true, nil
}

func changedDecisionConflict(ctx context.Context, p *profile, producer *conversation.WorkProducer, intent seam.WorkBindingIntent, coord seam.BindingCoordinate, cmd seam.WorkDispatchCommand) (bool, error) {
	auth, err := newMessageAuthority(p, intent, coord, false)
	if err != nil {
		return false, err
	}
	defer auth.Close()
	changed := cmd
	changed.Stream = !changed.Stream
	admission, err := p.store.NewWorkDispatch(producer, p.endpoint, changed)
	if err != nil {
		return false, err
	}
	_, err = auth.SendWork(ctx, admission, &sink{})
	if err == nil {
		return false, errors.New("changed decision replay was accepted")
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "decision_changed" {
		return false, fmt.Errorf("changed decision replay had unexpected refusal: %w", err)
	}
	return true, nil
}

func reopenDecision(ctx context.Context, root string, r receipt) (out receipt, runErr error) {
	f := flags{root: root, phase: "reopen", decisionWitness: true}
	p, err := openProfile(ctx, f, false)
	if err != nil {
		return r, err
	}
	defer func() {
		if closeErr := p.close(); closeErr != nil && runErr == nil {
			runErr = closeErr
		}
	}()
	r.LedgerIdentity = p.ledger.Identity()
	state := savedState{}
	if err := readJSON(filepath.Join(root, stateName), &state); err != nil {
		return r, err
	}
	if state.Schema != stateSchema || state.Decision == nil || state.LedgerIdentity != p.ledger.Identity() {
		return r, errors.New("decision witness state is incomplete")
	}
	producer, err := producerFor(ctx, p, state.Producer, state.ProducerRevision)
	if err != nil {
		return r, err
	}
	got, err := p.store.ReadWorkAdmissionDecision(ctx, producer, state.Decision.WorkOriginID, state.Decision.Command.CommandID)
	if err != nil {
		return r, err
	}
	if got.DecisionID != state.Decision.DecisionID || got.ReceiptID != state.Decision.ReceiptID || got.RequestDigest != state.Decision.RequestDigest || !reflect.DeepEqual(got.Command, state.Decision.Command) || got.Outcome != state.Decision.Outcome {
		return r, errors.New("fresh-host decision readback changed the refusal")
	}
	before, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	exact, err := replayDecision(ctx, p, producer, state.Binding, state.BindingCoordinate, state.Decision.Command, state.Decision.Observation)
	if err != nil {
		return r, err
	}
	changed, err := changedDecisionConflict(ctx, p, producer, state.Binding, state.BindingCoordinate, state.Decision.Command)
	if err != nil {
		return r, err
	}
	after, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if before != after || p.resources != nil {
		return r, errors.New("fresh-host refusal replay acquired resources or changed durable counts")
	}
	summary := decisionReceiptFor(&got)
	summary.ExactReplay, summary.ChangedReplayConflict = exact, changed
	summary.SinkFailureRetained = state.DecisionSinkFailure
	summary.PostPositiveReplay = state.DecisionPostPositive
	summary.CountsBefore, summary.CountsAfter = &before, &after
	r.AdmissionDecision, r.CountsBefore, r.CountsAfter = summary, &before, &after
	r.Replayed = true
	r.Outcome = "fresh-host refusal read and replayed without provider resources"
	return r, nil
}
