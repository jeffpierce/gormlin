package workexecution

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxRestartDeliveries bounds the children one boot delivers to their parents.
// The rest stay as they are and are found again at the next boot.
const maxRestartDeliveries = 200

type restartCounts struct {
	delivered, republished, interrupted, noDelivery, failed, deferred int
}

// deliverRestartedChildren runs once, when the executor starts. A child that
// was unfinished when Gormlin stopped is not resumed; its parent is told how it
// ended. A captured result the parent never received is published again, and a
// child with no captured result gets an interrupted outcome delivered the same
// way any other child result is.
func (e *Executor) deliverRestartedChildren(ctx context.Context) {
	cases, err := e.store.ClassifyChildrenAtRestart(ctx)
	if err != nil {
		e.log.Error("restarted children could not be read", "cause", boundedError(err))
		return
	}
	snapshot, err := e.readConfig(ctx)
	if err != nil {
		e.log.Error("restarted children could not be delivered: live config unreadable", "cause", boundedError(err))
		return
	}
	var n restartCounts
	attempts := 0
	for _, c := range cases {
		switch c.Case {
		case conversation.RestartDelivered:
			n.delivered++
			continue
		case conversation.RestartNoDelivery:
			n.noDelivery++
			continue
		}
		if attempts >= maxRestartDeliveries {
			n.deferred++
			continue
		}
		attempts++
		if err := e.deliverRestarted(ctx, c, snapshot.Revision); err != nil {
			n.failed++
			e.log.Warn("restarted child not delivered to its parent", "work_origin_id", safeID(c.Admission.WorkOriginID), "case", c.Case,
				"result_id", safeID(c.ResultID), "job_state", c.JobState, "parent_conversation_id", safeID(c.Admission.Producer.ConversationID), "cause", boundedError(err))
			continue
		}
		if c.Case == conversation.RestartRepublish {
			n.republished++
		} else {
			n.interrupted++
		}
	}
	if n.deferred > 0 {
		e.log.Warn("restart delivery bound reached", "bound", maxRestartDeliveries, "deferred", n.deferred)
	}
	e.log.Info("restarted children reconciled", "receipt", true, "children_checked", len(cases), "already_delivered", n.delivered,
		"republished", n.republished, "interrupted_delivered", n.interrupted, "no_delivery", n.noDelivery, "failed", n.failed, "deferred", n.deferred)
}

func (e *Executor) deliverRestarted(ctx context.Context, c conversation.ChildRestartCase, revision uint64) error {
	if c.Err != nil {
		return at("read_parent_transcript", c.Err)
	}
	if c.Delivery == nil {
		return protocol("restart_parent_selection_not_retained")
	}
	producer, err := e.openRestartProducer(ctx, c.Admission.Producer)
	if err != nil {
		return at("open_producer", err)
	}
	var obs seam.ChildResultObservation
	if c.Case == conversation.RestartInterrupt {
		source := conversation.RestartSource(c.Admission)
		obs, err = e.store.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: captureID(c.Admission.WorkOriginID, c.Admission.ProducerRevision, source),
			ProducerRevision: c.Admission.ProducerRevision, ChildWorkOriginID: c.Admission.WorkOriginID, Source: source})
		if err != nil {
			return at("capture_restart_interrupted", err)
		}
	} else if obs, err = e.store.ReadChildResult(ctx, producer, c.ResultID); err != nil {
		return at("read_child_result", err)
	}
	parent, err := e.store.ReadConversationCoordinate(ctx, c.Admission.Producer.ConversationID)
	if err != nil {
		return at("read_parent_coordinate", err)
	}
	enrollment := seam.WorkExecutionEnrollment{Command: *c.Delivery, Producer: c.Admission.Producer, OriginKind: "child", Target: c.Admission.Child}
	return e.publishOne(ctx, producer, enrollment, revision, parent, fmt.Sprintf("restart\x00%s", obs.ResultID), obs)
}

// openRestartProducer opens the producer a restarted child's parent result is
// published under. A Prime turn of the earlier run is rebuilt from the identity
// the child kept; other producers open through the host's factory.
func (e *Executor) openRestartProducer(ctx context.Context, identity seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
	if identity.Kind == conversation.MessageWorkProducerKind {
		return e.store.OpenRestartedMessageProducer(e.ctx, identity)
	}
	if e.openProducer == nil {
		return nil, protocol("producer_kind_unknown")
	}
	return e.openProducer(ctx, e.ctx, identity)
}
