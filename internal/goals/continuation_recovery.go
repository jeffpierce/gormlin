package goals

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type ContinuationRecoveryCandidate struct {
	Decision    seam.GoalContinuationDecision
	Disposition string
	CauseCode   string
	Cause       string
	CreatedAt   string
}

type ContinuationRecoveryPage struct {
	Candidates []ContinuationRecoveryCandidate
	NextCursor string
}

func (s *Store) ListUnboundContinuationRecovery(ctx context.Context, principal, standing seam.OpaqueID, cursor string, limit int) (ContinuationRecoveryPage, error) {
	if principal == "" || standing == "" {
		return ContinuationRecoveryPage{}, fmt.Errorf("goals: exact recovery owner scope required")
	}
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return ContinuationRecoveryPage{}, fmt.Errorf("goals: recovery page size must be 1..100")
	}
	afterTime, afterID, err := decodeCursor(cursor)
	if err != nil {
		return ContinuationRecoveryPage{}, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return ContinuationRecoveryPage{}, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT d.decision_json,d.created_at FROM goal_continuation_decisions d JOIN goals g ON g.goal_id=d.goal_id
		WHERE g.principal_id=? AND g.standing_agent_id=? AND json_extract(d.decision_json,'$.outcome')=?
		AND COALESCE(json_extract(d.decision_json,'$.continuation_command_id'),'')<>''
		AND json_extract(d.decision_json,'$.inbox_binding') IS NULL
		AND NOT EXISTS(SELECT 1 FROM goal_continuation_inbox_bindings b WHERE b.decision_id=d.decision_id)
		AND NOT EXISTS(SELECT 1 FROM goal_continuation_recovery_observations r WHERE r.decision_id=d.decision_id
			AND json_extract(r.observation_json,'$.disposition')='superseded')
		AND (d.created_at>? OR (d.created_at=? AND d.decision_id>?))
		ORDER BY d.created_at,d.decision_id LIMIT ?`, string(principal), string(standing), seam.GoalBoundaryContinueReady, afterTime, afterTime, afterID, limit+1)
	if err != nil {
		return ContinuationRecoveryPage{}, err
	}
	defer rows.Close()
	type stored struct {
		raw, created string
		decision     seam.GoalContinuationDecision
	}
	items := make([]stored, 0, limit+1)
	for rows.Next() {
		var item stored
		if err = rows.Scan(&item.raw, &item.created); err != nil {
			return ContinuationRecoveryPage{}, err
		}
		if err = json.Unmarshal([]byte(item.raw), &item.decision); err != nil {
			return ContinuationRecoveryPage{}, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return ContinuationRecoveryPage{}, err
	}
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	page := ContinuationRecoveryPage{Candidates: make([]ContinuationRecoveryCandidate, 0, len(items))}
	if err = rows.Close(); err != nil {
		return ContinuationRecoveryPage{}, err
	}
	for _, item := range items {
		candidate := ContinuationRecoveryCandidate{Decision: item.decision, CreatedAt: item.created,
			Disposition: "eligible"}
		var state seam.GoalState
		if err = tx.QueryRow(ctx, `SELECT state FROM goals WHERE goal_id=?`, string(item.decision.GoalID)).Scan(&state); err != nil {
			return ContinuationRecoveryPage{}, err
		}
		caseLater, queryErr := hasLaterGoalBoundary(ctx, tx, item.decision.GoalID, item.created, item.decision.DecisionID)
		if queryErr != nil {
			return ContinuationRecoveryPage{}, queryErr
		}
		caseLifecycle, queryErr := hasLaterLifecycleCommand(ctx, tx, item.decision.GoalID, item.decision.GoalRevision)
		if queryErr != nil {
			return ContinuationRecoveryPage{}, queryErr
		}
		switch {
		case state != seam.GoalActive:
			candidate.Disposition, candidate.CauseCode, candidate.Cause = "superseded", "goal_not_active", "The goal is no longer active."
		case caseLater:
			candidate.Disposition, candidate.CauseCode, candidate.Cause = "superseded", "later_goal_boundary", "A later goal boundary superseded this continuation intent."
		case caseLifecycle:
			candidate.Disposition, candidate.CauseCode, candidate.Cause = "superseded", "later_lifecycle_command", "A later pause, stop, resume, or completion superseded this continuation intent."
		}
		page.Candidates = append(page.Candidates, candidate)
	}
	if more && len(items) > 0 {
		last := items[len(items)-1]
		page.NextCursor = encodeCursor(last.created, string(last.decision.DecisionID))
	}
	return page, nil
}

func hasLaterGoalBoundary(ctx context.Context, tx *ledger.ReadTx, goal seam.OpaqueID, created string, decision seam.OpaqueID) (bool, error) {
	var count int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM goal_continuation_decisions WHERE goal_id=? AND (created_at>? OR (created_at=? AND decision_id>?))`, string(goal), created, created, string(decision)).Scan(&count)
	return count > 0, err
}

func hasLaterLifecycleCommand(ctx context.Context, tx *ledger.ReadTx, goal seam.OpaqueID, revision uint64) (bool, error) {
	var count int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM goal_commands WHERE goal_id=? AND CAST(json_extract(receipt_json,'$.revision') AS INTEGER)>?
		AND json_extract(receipt_json,'$.action') IN ('pause','stop','resume','complete')`, string(goal), revision).Scan(&count)
	return count > 0, err
}

func (s *Store) RecordContinuationRecoveryObservation(ctx context.Context, decisionID seam.OpaqueID, observation seam.GoalContinuationRecoveryObservation) error {
	if decisionID == "" || !validRecoveryObservation(observation) {
		return fmt.Errorf("goals: exact continuation recovery observation required")
	}
	if observation.ObservedAt.IsZero() {
		observation.ObservedAt = time.Now().UTC()
	}
	identity := observation
	identity.ObservedAt = time.Time{}
	body, err := json.Marshal(identity)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(append([]byte(string(decisionID)+"\n"), body...))
	key := hex.EncodeToString(sum[:])
	encoded, err := json.Marshal(observation)
	if err != nil {
		return err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var decisionJSON string
	if err = tx.QueryRow(ctx, `SELECT decision_json FROM goal_continuation_decisions WHERE decision_id=?`, string(decisionID)).Scan(&decisionJSON); err != nil {
		return err
	}
	var decision seam.GoalContinuationDecision
	if err = json.Unmarshal([]byte(decisionJSON), &decision); err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `INSERT OR IGNORE INTO goal_continuation_recovery_observations(observation_key,decision_id,observed_at,observation_json) VALUES(?,?,?,?)`, key, string(decisionID), observation.ObservedAt.UTC().Format(time.RFC3339Nano), string(encoded))
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if changed != 0 {
		attrs := []any{"goal_id", decision.GoalID, "decision_id", decisionID, "boundary_operation_id", decision.BoundaryOperationID,
			"boundary_command_id", decision.BoundaryCommandID, "disposition", observation.Disposition, "cause_code", observation.CauseCode,
			"conversation_id", observation.Target.ConversationID, "head_id", observation.Target.HeadID,
			"generation", observation.Target.Generation, "configuration_revision", recoveryConfigRevision(observation.Route)}
		if observation.Route != nil {
			attrs = append(attrs, "account_id", observation.Route.AccountID, "route_instance_id", observation.Route.RouteInstanceID,
				"route_type_id", observation.Route.RouteTypeID, "billing_lane_id", observation.Route.BillingLaneID,
				"vendor_model_id", observation.Route.VendorModelID, "execution_mode", observation.Route.ExecutionMode)
		}
		s.logEvent("goal continuation recovery observed", attrs...)
	}
	return nil
}

func loadContinuationRecoveryObservations(ctx context.Context, tx *ledger.ReadTx, decisionID seam.OpaqueID) ([]seam.GoalContinuationRecoveryObservation, bool, error) {
	rows, err := tx.Query(ctx, `SELECT observation_json FROM goal_continuation_recovery_observations WHERE decision_id=? ORDER BY observed_at,observation_key LIMIT ?`, string(decisionID), goalHistoryPage+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	items := make([]seam.GoalContinuationRecoveryObservation, 0, goalHistoryPage)
	for rows.Next() {
		var raw string
		var item seam.GoalContinuationRecoveryObservation
		if err = rows.Scan(&raw); err != nil {
			return nil, false, err
		}
		if err = json.Unmarshal([]byte(raw), &item); err != nil {
			return nil, false, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(items) > goalHistoryPage
	if more {
		items = items[:goalHistoryPage]
	}
	if items == nil {
		items = []seam.GoalContinuationRecoveryObservation{}
	}
	return items, more, nil
}

func validRecoveryObservation(o seam.GoalContinuationRecoveryObservation) bool {
	if o.Disposition != "admitted" && o.Disposition != "superseded" && o.Disposition != "target_unavailable" && o.Disposition != "selection_failed" && o.Disposition != "admission_failed" {
		return false
	}
	if o.Target.ConversationID == "" || o.Target.StandingAgentID == "" || o.Target.Generation < 0 || !utf8.ValidString(o.Cause) || len(o.Cause) > 512 {
		return false
	}
	if len(o.CauseCode) > 96 || !utf8.ValidString(o.CauseCode) {
		return false
	}
	if o.Route != nil && (o.Route.AccountID == "" || o.Route.RouteInstanceID == "" || o.Route.RouteTypeID == "" || o.Route.BillingLaneID == "" || o.Route.VendorModelID == "" || o.Route.ConfigurationRevision == 0) {
		return false
	}
	return true
}

func recoveryConfigRevision(route *seam.GoalContinuationRecoveryRoute) uint64 {
	if route == nil {
		return 0
	}
	return route.ConfigurationRevision
}
