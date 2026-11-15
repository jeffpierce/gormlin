package workexecution

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (e *Executor) deliverRestarted(ctx context.Context, c conversation.ChildRestartCase, revision uint64) error {
	if c.Err != nil {
		return at("read_parent_transcript", c.Err)
	}
	parent, err := e.store.ReadConversationCoordinate(ctx, c.Admission.Producer.ConversationID)
	if err != nil {
		return at("read_parent_coordinate", err)
	}
	producer, err := e.openRestartProducer(ctx, c)
	if err != nil {
		return at("open_producer", err)
	}
	var obs seam.ChildResultObservation
	if c.Case == conversation.RestartInterrupt || c.Case == conversation.RestartDecision || c.Case == conversation.RestartResult {
		source := conversation.RestartSource(c.Admission)
		if c.Case == conversation.RestartDecision || c.Case == conversation.RestartResult {
			if c.Source == nil {
				return protocol("restart_retained_source_missing")
			}
			source = *c.Source
		}
		obs, err = e.store.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: captureID(c.Admission.WorkOriginID, c.Admission.ProducerRevision, source),
			ProducerRevision: c.Admission.ProducerRevision, ChildWorkOriginID: c.Admission.WorkOriginID, Source: source})
		if err != nil {
			return at("capture_restart_interrupted", err)
		}
	} else if obs, err = e.store.ReadChildResult(ctx, producer, c.ResultID); err != nil {
		return at("read_child_result", err)
	}
	enrollment := seam.WorkExecutionEnrollment{Command: *c.Delivery, Producer: c.Admission.Producer, OriginKind: "child", Target: c.Admission.Child}
	return e.publishOne(ctx, producer, enrollment, revision, parent, fmt.Sprintf("restart\x00%s", obs.ResultID), obs)
}

// A missing parent selection must not discard the original child outcome.
// Capture it durably for review without manufacturing a delivery route.
func (e *Executor) captureRestartOutcomeForReview(ctx context.Context, c conversation.ChildRestartCase) error {
	if c.Source == nil {
		return protocol("restart_retained_source_missing")
	}
	producer, err := e.openRestartProducer(ctx, c)
	if err != nil {
		return at("open_producer", err)
	}
	_, err = e.store.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: captureID(c.Admission.WorkOriginID, c.Admission.ProducerRevision, *c.Source),
		ProducerRevision: c.Admission.ProducerRevision, ChildWorkOriginID: c.Admission.WorkOriginID, Source: *c.Source})
	return err
}

// openRestartProducer opens the producer a restarted child's parent result is
// published under. A Prime turn of the earlier run is rebuilt from the identity
// the child kept; other producers open through the host's factory.
func (e *Executor) openRestartProducer(ctx context.Context, c conversation.ChildRestartCase) (*conversation.WorkProducer, error) {
	identity := c.Admission.Producer
	if identity.Kind == conversation.MessageWorkProducerKind {
		return e.store.OpenRestartedMessageProducer(e.ctx, c.Candidate())
	}
	if e.openProducer == nil {
		return nil, protocol("producer_kind_unknown")
	}
	return e.openProducer(ctx, e.ctx, identity)
}

// conversationMissing reports whether err carries the parent conversation's
// deletion, which leaves the child's result no conversation to land in.
func conversationMissing(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing
}
