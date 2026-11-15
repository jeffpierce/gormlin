package workexecution

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A bounded source outbox scan publishes into the common conversation inbox.
// The retained enrolled wire state means publication, never provider completion.
func (e *Executor) reconcileJobResults(ctx context.Context, revision uint64) error {
	if e.jobResults == nil {
		return nil
	}
	rows, err := e.jobResults.PendingJobResults(ctx, 4)
	if err != nil {
		return at("list_job_results", err)
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		pub, deliveryErr := e.jobPublisher.PublishJobResult(ctx, row.ResultID, revision)
		delivery := seam.JobResultDelivery{State: seam.JobResultEnrolled, Publication: &pub}
		if deliveryErr != nil {
			delivery.State, delivery.ReasonCode, delivery.Publication = seam.JobResultHeld, jobDeliveryReason("publication", deliveryErr), row.Publication
		}
		_, recordErr := e.jobResults.RecordJobResultDelivery(ctx, row.ResultID, row.Revision, delivery)
		if recordErr != nil {
			e.notes.Fail(e.log, slog.LevelError, "retain:"+string(row.ResultID), boundedError(recordErr), "job result delivery retention incomplete",
				"receipt", true, "result_id", row.ResultID, "job_id", row.Result.Source.JobID, "effect", "delivery state not saved; retried each pass", "cause", boundedError(recordErr))
			continue
		}
		e.notes.Recover(e.log, "retain:"+string(row.ResultID), "job result delivery retention recovered", "result_id", row.ResultID)
		if row.State != delivery.State || row.ReasonCode != delivery.ReasonCode {
			fields := []any{"receipt", true, "delivery_kind", "conversation_inbox", "result_id", row.ResultID,
				"job_id", row.Result.Source.JobID, "job_attempt_id", row.Result.Source.JobAttemptID,
				"parent_operation_id", row.Result.Parent.OperationID, "state", delivery.State,
				"reason", delivery.ReasonCode, "source_config_revision", row.Result.Parent.ConfigRevision,
				"requested_wake_config_revision", revision}
			if delivery.Publication != nil {
				fields = append(fields, "wake_origin_id", delivery.Publication.Wake.WorkOriginID,
					"wake_config_revision", delivery.Publication.Wake.ConfigRevision)
			}
			if deliveryErr != nil {
				fields = append(fields, "cause", boundedError(deliveryErr))
			}
			e.log.Info("job result delivery observed", fields...)
		}
	}
	return nil
}

func jobDeliveryReason(stage string, err error) string {
	reason := "job_result_" + stage + "_held"
	var typed seam.TypedError
	if errors.As(err, &typed) {
		switch typed.UnderlyingCause.Type {
		case "job_result_delivery_unknown", "job_result_source_evidence_unavailable", "job_result_withdrawn":
			return typed.UnderlyingCause.Type
		}
		if typed.Code != "" {
			reason += ":" + string(typed.Code)
		}
	}
	return trim(reason, 128)
}
