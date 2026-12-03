package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/policypark"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// policyParkRecoveryTimeout bounds one recovery pass over the active parks.
const policyParkRecoveryTimeout = 5 * time.Second

// policyParkHost owns only recovery scheduling. Conversation and usage retain
// the ruling/admission/effect authority; message retains original terminal work.
type policyParkHost struct {
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
	store      *conversation.Store
	messages   *message.Authority
	rulings    *policypark.Controller
	log        *slog.Logger
	lastCauses map[seam.OpaqueID]string
	alerts     *policyParkAlerts
}

func (n *windowNormal) composePolicyParks(w *windowStartup, d windowDeps, alertStore *alerts.Store) error {
	timePolicy, ok := n.deps.Usage.(seam.TimePolicyReader)
	if !ok {
		return errors.New("policy park time meter requires the admission usage authority")
	}
	moneyPolicy, ok := n.deps.Usage.(seam.MoneyPolicyReader)
	if !ok {
		return errors.New("policy park money meter requires the admission usage authority")
	}
	rulings, err := policypark.NewController(w.store, d.configAuthority, w.log)
	if err != nil {
		return err
	}
	if alertStore == nil {
		return errors.New("policy park alerts require the composed alerts store")
	}
	ctx, cancel := context.WithCancel(w.ctx)
	host := &policyParkHost{ctx: ctx, cancel: cancel, done: make(chan struct{}), store: w.store,
		messages: n.authority, rulings: rulings, log: w.log,
		lastCauses: make(map[seam.OpaqueID]string), alerts: newPolicyParkAlerts(alertStore, w.log)}
	n.policyParks = host
	n.deps.PolicyParks, n.deps.PolicyParkRulings = w.store, host
	// Both meters read the same usage authority used by admission/effect.
	n.deps.TimePolicy = timePolicy
	n.deps.MoneyPolicy = moneyPolicy
	go host.run(n.stateHub.Subscribe(seam.StateTopicGlobalWork))
	return nil
}

func (h *policyParkHost) RulePolicyPark(ctx context.Context, command seam.PolicyParkRulingCommand) (seam.PolicyParkRulingReceipt, error) {
	receipt, err := h.rulings.RulePolicyPark(ctx, command)
	if err == nil && receipt.Action == seam.PolicyParkCancel && receipt.State == "cancel_requested" {
		// A stale ready card can race grant consumption. Reach the actual
		// current worker immediately as well as retaining the durable fence.
		// NotFound leaves cold recovery responsible; it is not cancellation proof.
		outcome, cancelErr := h.messages.Cancel(seam.WithCancelActor(ctx, "policy_park:"+string(receipt.ParkID), "policy_park.cancel"), receipt.OperationID)
		h.log.Info("policypark.cancel_signalled", "module", "conversation", "operation_id", receipt.OperationID,
			"park_id", receipt.ParkID, "ruling_command_id", receipt.CommandID, "runtime_outcome", outcome,
			"terminal_written", false)
		if cancelErr != nil {
			h.log.Warn("policypark.cancel_signal_unavailable", "effect", "parked_work_may_keep_running", "module", "conversation", "operation_id", receipt.OperationID,
				"park_id", receipt.ParkID, "cause_type", fmt.Sprintf("%T", cancelErr), "terminal_written", false)
		}
	}
	return receipt, err
}

func (h *policyParkHost) Close() {
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(windowCloseTimeout):
		h.log.Warn("policypark.host_close_pending", "effect", "shutdown_continues_without_policy_park_host", "module", "conversation", "cause", "close_timeout", "terminal_written", false)
	}
}

// run recovers the active parks once at start and again only when a park is
// created, ruled on or settled, or when work ends (an operation that held a
// park may have left without settling it). A failed pass is retried on a
// backoff while it keeps failing.
func (h *policyParkHost) run(work *statewatch.Signal) {
	defer close(h.done)
	wake := h.store.SubscribePolicyParks()
	defer wake.Close()
	defer work.Close()
	statewatch.Relay(h.ctx.Done(), work.C(), wake)
	h.log.Info("policypark.recovery_started", "module", "conversation", "receipt", true,
		"wakes_on", "policy park created, ruled or settled; work ended; a failed pass's retry")
	retry := statewatch.Backoff{First: time.Second, Max: time.Minute}
	statewatch.Loop{Wake: wake.C(), Gap: time.Second, Pass: func(started time.Time) time.Time {
		ctx, cancel := context.WithTimeout(h.ctx, policyParkRecoveryTimeout)
		defer cancel()
		failed, err := h.restore(ctx)
		switch {
		case err == nil:
			delete(h.lastCauses, "park_recovery")
		case h.ctx.Err() != nil:
			// Shutdown ended the cycle; that is not a recovery failure.
			return time.Time{}
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			h.observeCause("park_recovery", "recovery_timeout", ctx.Err().Error(), "elapsed_ms", time.Since(started).Milliseconds())
		default:
			h.observeError("park_recovery", err)
		}
		if err == nil && !failed {
			retry.Reset()
			return time.Time{}
		}
		return time.Now().Add(retry.Next())
	}}.Run(h.ctx)
}

// restore re-admits every active park whose operation is not running here and
// syncs the alerts to the active set. failed reports that a park could not be
// restored this pass.
func (h *policyParkHost) restore(ctx context.Context) (bool, error) {
	var after seam.OpaqueID
	seen := make(map[seam.OpaqueID]bool)
	var active []seam.PolicyParkView
	failed := false
	for {
		page, err := h.store.ReadPolicyParks(ctx, seam.PolicyParkQuery{After: after, Limit: 100})
		if err != nil {
			return failed, err
		}
		active = append(active, page.Items...)
		for _, park := range page.Items {
			seen[park.ParkID] = true
			if err = h.messages.RestorePolicyPark(ctx, park.OperationID, park.ParkID, policyJournalSink{}); err != nil {
				h.observeError(park.ParkID, err)
				failed = true
			} else {
				delete(h.lastCauses, park.ParkID)
			}
		}
		if !page.HasMore {
			break
		}
		if len(page.Items) == 0 || string(page.Items[len(page.Items)-1].ParkID) <= string(after) {
			return failed, errors.New("policy park recovery cursor did not advance")
		}
		after = page.Items[len(page.Items)-1].ParkID
	}
	// The active set is complete here; alerts follow it exactly.
	h.alerts.sync(active)
	for id := range h.lastCauses {
		if id != "park_recovery" && !seen[id] {
			delete(h.lastCauses, id)
		}
	}
	return failed, nil
}

// observeError names the error's type and its own text (gormlin_bugs:610: the
// type alone hid why a park would not restore).
func (h *policyParkHost) observeError(id seam.OpaqueID, err error) {
	cause, text := fmt.Sprintf("%T", err), err.Error()
	var typed seam.TypedError
	if errors.As(err, &typed) {
		cause = string(typed.Code) + "/" + typed.UnderlyingCause.Type
		if typed.UnderlyingCause.Message != "" {
			text += " (cause: " + typed.UnderlyingCause.Message + ")"
		}
	}
	h.observeCause(id, cause, text)
}

// observeCause warns once per change of cause (type and text) for one park or
// for the recovery pass itself.
func (h *policyParkHost) observeCause(id seam.OpaqueID, cause, text string, attrs ...any) {
	if h.lastCauses[id] == cause+"\n"+text {
		return
	}
	h.lastCauses[id] = cause + "\n" + text
	h.log.Warn("policypark.recovery_pending", append([]any{"effect", "parked_work_not_resumed_yet", "module", "conversation",
		"park_or_recovery_id", id, "cause_type", cause, "cause", text, "provider_dispatch_attempted", false, "terminal_written", false}, attrs...)...)
}

// Restored work publishes through message's journalSink before these callbacks.
// The normal conversation frame consumer hydrates that same authoritative log.
type policyJournalSink struct{}

func (policyJournalSink) Accepted(seam.Accepted) error { return nil }
func (policyJournalSink) Emit(seam.StreamEvent) error  { return nil }
func (policyJournalSink) Result(seam.Result) error     { return nil }
func (policyJournalSink) Error(seam.ErrorEvent) error  { return nil }
