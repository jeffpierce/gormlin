package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Old receipts are retained evidence, never reconstructed pre-dispatch intent.
// Their final usage blob cannot prove coverage across earlier tool requests.
func (s *Store) ImportHistorical(ctx context.Context) (int, error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(ctx, `SELECT r.receipt_json FROM receipts r LEFT JOIN usage_attempts u ON u.source_receipt_id=r.receipt_id WHERE u.attempt_id IS NULL ORDER BY r.created_at,r.receipt_id`)
	if err != nil {
		return 0, err
	}
	var candidates []seam.Receipt
	for rows.Next() {
		if err = ctx.Err(); err != nil {
			rows.Close()
			return 0, err
		}
		var raw string
		if err = rows.Scan(&raw); err != nil {
			rows.Close()
			return 0, err
		}
		var r seam.Receipt
		if err = json.Unmarshal([]byte(raw), &r); err != nil {
			rows.Close()
			return 0, err
		}
		if len(r.UsageAttemptIDs) == 0 && r.Recovery == nil && r.ActualBinding != nil && r.Timing.DispatchStartedAt != nil {
			candidates = append(candidates, r)
		}
		if len(candidates) > 10000 {
			rows.Close()
			return 0, fmt.Errorf("historical usage import exceeds bounded batch")
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for _, r := range candidates {
		at := r.Timing.AcceptedAt
		if at.IsZero() {
			at = r.CreatedAt
		}
		a := seam.UsageAttribution{AttemptID: seam.NewOpaqueID(), OperationID: r.OperationID, TraceID: r.TraceID, CommandID: r.CommandID, MessageID: r.Causal.MessageID, MessageGeneration: r.Causal.MessageGeneration, ConversationID: r.Causal.ConversationID, HeadID: r.Causal.ConversationHeadID, RequestedBinding: r.IntendedBinding, SelectedBinding: *r.ActualBinding, ConfigRevision: r.ConfigRevision, AdmittedAt: at, Historical: true, AuthEvidenceClass: "unknown", SourceReceiptID: r.ReceiptID, ProviderSession: r.ProviderSession, Metadata: seam.UsageBindingMetadata{BillingLaneID: r.Billing.BillingLaneID, IntendedClass: r.Billing.IntendedClass}}
		if r.CredentialReferenceID != nil {
			a.CredentialReferenceID = *r.CredentialReferenceID
		}
		if r.CredentialGeneration != nil {
			a.CredentialGeneration = *r.CredentialGeneration
		}
		if r.Continuation != nil {
			a.CredentialSource = r.Continuation.CredentialSource
			a.NativeContextMode = r.Continuation.Mode
		}
		v := seam.UsageAttemptView{Attribution: a, EffectAt: r.Timing.DispatchStartedAt, FinishedAt: r.Timing.TerminalAt, Outcome: string(r.Outcome), Coverage: "unknown", Reason: "historical_receipt_partial_no_dispatch_intent", UsageEvidenceClass: "unknown", ReceiptID: r.ReceiptID, ProviderSession: r.ProviderSession}
		var observation *seam.UsageObservation
		if r.Usage != nil {
			facts, factErr := numericFacts(r.Usage.Facts)
			if factErr == nil {
				observation = &seam.UsageObservation{Source: r.Usage.Source, SourceKey: string(r.ReceiptID), Scope: "request_cumulative", RawFacts: facts, ObservedServiceTier: r.Usage.ObservedServiceTier, ObservedAt: r.CreatedAt, EvidenceClass: r.Usage.Confidence, Reason: v.Reason}
				observation.Counters = historicalCounters(r.Usage.Source, facts)
				v.Counters = observation.Counters
				v.LastObservation = observation
				v.LastSource = observation.Source
				v.LastObservedAt = &observation.ObservedAt
				v.UsageEvidenceClass = observation.EvidenceClass
				v.EvidenceCount = 1
				v.FirstEvidenceID = seam.NewOpaqueID()
				v.LatestEvidenceID = v.FirstEvidenceID
				v.LastObservationID = v.FirstEvidenceID
				if hasCounters(v.Counters) {
					v.Coverage = "partial"
				}
			}
		}
		if err = insertAttempt(ctx, tx, v, string(r.ReceiptID)); err != nil {
			return 0, err
		}
		if observation != nil {
			raw, _ := json.Marshal(observation)
			if _, err = tx.Exec(ctx, `INSERT INTO usage_observations VALUES(?,?,?,?,?)`, string(v.FirstEvidenceID), string(a.AttemptID), "historical:"+string(r.ReceiptID), observation.ObservedAt.UnixNano(), string(raw)); err != nil {
				return 0, err
			}
		}
	}
	if len(candidates) > 0 {
		if err = bump(ctx, tx); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	s.log.Info("usage: historical receipts imported", "module", "usage", "receipt", true, "count", len(candidates), "coverage", "partial", "intent_reconstructed", false)
	return len(candidates), nil
}

func historicalCounters(source string, raw json.RawMessage) seam.UsageCounters {
	var m map[string]*int64
	if json.Unmarshal(raw, &m) != nil {
		return seam.UsageCounters{}
	}
	// Only this known old codec stored already-inclusive input. All other legacy
	// sources keep their numeric evidence without guessing its normalization.
	if source != "codex.app-server.turn/tokenUsage" {
		return seam.UsageCounters{}
	}
	c := seam.UsageCounters{InputTokens: m["input_tokens"], OutputTokens: m["output_tokens"], CacheReadTokens: m["cached_input_tokens"], ReasoningTokens: m["reasoning_output_tokens"], TotalTokens: m["total_tokens"]}
	if validateCounters(c) != nil {
		return seam.UsageCounters{}
	}
	return c
}
