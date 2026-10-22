package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreviousCompletedContextAttempt reads only durable, completed usage from the
// same conversation and logical model selection, before the supplied admission.
func (s *Store) PreviousCompletedContextAttempt(ctx context.Context, latest seam.UsageAttribution) (*seam.UsageAttemptView, error) {
	if latest.ConversationID == "" || latest.AttemptID == "" || latest.AdmittedAt.IsZero() {
		return nil, errors.New("context fallback scope is incomplete")
	}
	query := `SELECT projection_json FROM usage_attempts WHERE conversation_id=? AND attempt_id<>?
	 AND (admitted_ns<? OR (admitted_ns=? AND attempt_id<?))
	 AND json_extract(projection_json,'$.finished_at') IS NOT NULL
	 AND json_extract(projection_json,'$.last_observation.complete')=1
	 AND ((json_extract(projection_json,'$.last_observation.scope')='request_cumulative'
	       AND json_extract(projection_json,'$.last_observation.counters.input_tokens')>=0)
	   OR (json_extract(projection_json,'$.last_observation.scope')='thread_cumulative'
	       AND json_extract(projection_json,'$.last_observation.last.input_tokens')>=0))
	 AND COALESCE(json_extract(attribution_json,'$.purpose'),'') <> 'context_compaction'`
	args := []any{string(latest.ConversationID), string(latest.AttemptID), latest.AdmittedAt.UnixNano(), latest.AdmittedAt.UnixNano(), string(latest.AttemptID)}
	if selected := latest.SelectedRouteModel; selected != nil {
		query += ` AND json_extract(attribution_json,'$.selected_route_model.account_id')=?
		 AND json_extract(attribution_json,'$.selected_route_model.route_instance_id')=?
		 AND json_extract(attribution_json,'$.selected_route_model.route_type_id')=?
		 AND json_extract(attribution_json,'$.selected_route_model.billing_lane_id')=?
		 AND json_extract(attribution_json,'$.selected_route_model.vendor_model_id')=?
		 AND json_extract(attribution_json,'$.selected_route_model.execution_mode')=?
		 AND COALESCE(json_extract(attribution_json,'$.selected_route_model.explicit_unverified'),0)=?`
		args = append(args, string(selected.AccountID), string(selected.RouteInstanceID), string(selected.RouteTypeID),
			string(selected.BillingLaneID), selected.VendorModelID, string(selected.ExecutionMode), selected.ExplicitUnverified)
	} else {
		binding := latest.SelectedBinding
		if binding.AccountID == "" || binding.RouteInstanceID == "" || binding.RouteTypeID == "" || binding.VendorModelID == "" || latest.Metadata.BillingLaneID == "" {
			return nil, errors.New("context fallback selection is incomplete")
		}
		query += ` AND json_extract(attribution_json,'$.selected_route_model') IS NULL
		 AND json_extract(attribution_json,'$.selected_binding.account_id')=?
		 AND json_extract(attribution_json,'$.selected_binding.route_instance_id')=?
		 AND json_extract(attribution_json,'$.selected_binding.route_type_id')=?
		 AND json_extract(attribution_json,'$.selected_binding.vendor_model_id')=?
		 AND json_extract(attribution_json,'$.selected_binding.execution_mode')=?
		 AND json_extract(attribution_json,'$.metadata.billing_lane_id')=?`
		args = append(args, string(binding.AccountID), string(binding.RouteInstanceID), string(binding.RouteTypeID),
			binding.VendorModelID, string(binding.ExecutionMode), string(latest.Metadata.BillingLaneID))
	}
	query += ` ORDER BY admitted_ns DESC,attempt_id DESC LIMIT 1`
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	var raw string
	err = tx.QueryRow(ctx, query, args...).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var view seam.UsageAttemptView
	if err := json.Unmarshal([]byte(raw), &view); err != nil {
		return nil, err
	}
	if view.Attribution.ConversationID != latest.ConversationID || view.Attribution.AttemptID == latest.AttemptID || view.FinishedAt == nil {
		return nil, errors.New("context fallback scope mismatch")
	}
	if err := restoreContextObservationID(ctx, tx, &view); err != nil {
		return nil, err
	}
	return &view, nil
}
