package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
)

func reopen(ctx context.Context, root string, r receipt) (out receipt, runErr error) {
	f := flags{root: root, phase: "reopen"}
	p, err := openProfile(ctx, f, false)
	if err != nil {
		return r, err
	}
	defer func() {
		if e := p.close(); e != nil && runErr == nil {
			runErr = e
		}
	}()
	r.LedgerIdentity = p.ledger.Identity()
	state := savedState{}
	if err := readJSON(filepath.Join(root, stateName), &state); err != nil {
		return r, err
	}
	if state.Schema != stateSchema || state.LedgerIdentity != r.LedgerIdentity || len(state.Dispatches) == 0 {
		return r, errors.New("saved workcanary state is incomplete")
	}
	producer, err := producerFor(ctx, p, state.Producer, state.ProducerRevision)
	if err != nil {
		return r, err
	}
	coord := state.BindingCoordinate
	auth, err := newMessageAuthority(p, state.Binding, coord, false)
	if err != nil {
		return r, err
	}
	defer auth.Close()
	beforeCounts, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	for _, saved := range state.Dispatches {
		admission, err := p.store.NewWorkDispatch(producer, p.endpoint, saved.Command)
		if err != nil {
			return r, err
		}
		replaySink := &sink{}
		result, err := auth.SendWork(ctx, admission, replaySink)
		if err != nil {
			return r, fmt.Errorf("replay %s: %w", saved.Kind, err)
		}
		if !result.Replayed || result.Accepted.OperationID == "" {
			return r, errors.New("reopen replay was not the saved acceptance")
		}
		if replaySink.accepted != 0 || replaySink.events != 0 || replaySink.results != 0 || replaySink.errors != 0 {
			return r, errors.New("reopen replay emitted a synthetic sink lifecycle")
		}
		invocation, err := p.store.ReadWorkInvocation(ctx, producer, saved.OriginID)
		if err != nil {
			return r, err
		}
		if !reflect.DeepEqual(result.Accepted, invocation.Accepted) {
			return r, errors.New("reopen returned an altered acceptance")
		}
		if invocation.Accepted.OperationID != saved.OperationID || invocation.Accepted.ReceiptID != saved.AcceptanceReceipt || invocation.State != saved.TerminalState {
			return r, errors.New("reopen replay changed the saved durable terminal correlation")
		}
		if saved.TerminalOutcome != "" && (invocation.Result == nil || invocation.Result.Outcome != saved.TerminalOutcome) {
			return r, errors.New("reopen replay changed the saved terminal outcome")
		}
		changed := saved.Command
		changed.Stream = !changed.Stream
		changedAdmission, err := p.store.NewWorkDispatch(producer, p.endpoint, changed)
		if err != nil {
			return r, err
		}
		if _, err = auth.SendWork(ctx, changedAdmission, &sink{}); err == nil {
			return r, errors.New("changed replay was accepted")
		}
	}
	afterCounts, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if afterCounts != beforeCounts {
		return r, fmt.Errorf("replay changed durable counts: before=%+v after=%+v", beforeCounts, afterCounts)
	}
	r.CountsBefore, r.CountsAfter = &beforeCounts, &afterCounts
	r.Dispatches = state.Dispatches
	r.Replayed = true
	r.Outcome = "replayed saved admissions with no provider runtime"
	return r, nil
}
