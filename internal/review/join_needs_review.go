package review

import (
	"context"
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// State review reads from other owners: the DAG run job (task titles) and the
// conversation owner's in-process dispatch journal and work registry. The
// composition root connects both through SetConversationStore and
// SetTaskTitleReader; until then each read fails naming the missing source.

// ConversationEvidence is the conversation owner's narrow read surface review
// needs (internal/conversation/work_join_reads.go).
type ConversationEvidence interface {
	AcceptedDispatchEvidence(context.Context, seam.OpaqueID) (seam.Accepted, *seam.AcceptedOrigin, seam.SurfaceEndpoint, error)
	OperationToolStarted(seam.OpaqueID, string) bool
	WorkOriginSelection(seam.OpaqueID) (seam.WorkBindingIntent, *seam.RouteModelCoordinate, error)
	ConversationCoordinateCurrent(context.Context, seam.ConversationCoordinate) (bool, error)
}

// TaskTitleReader is the DAG owner's task-title read.
type TaskTitleReader interface {
	TaskTitle(context.Context, seam.OpaqueID, seam.OpaqueID) (string, error)
}

var joined struct {
	mu            sync.RWMutex
	conversations ConversationEvidence
	titles        TaskTitleReader
}

var (
	errNoConversationEvidence = errors.New("review: conversation evidence is not connected (SetConversationStore)")
	errNoTaskTitles           = errors.New("review: DAG task titles are not connected (SetTaskTitleReader)")
)

// SetTaskTitleReader connects the DAG owner's task titles.
func (s *Store) SetTaskTitleReader(r TaskTitleReader) {
	joined.mu.Lock()
	joined.titles = r
	joined.mu.Unlock()
}

func setConversationEvidence(c ConversationEvidence) {
	joined.mu.Lock()
	joined.conversations = c
	joined.mu.Unlock()
}

func conversationEvidence() (ConversationEvidence, error) {
	joined.mu.RLock()
	defer joined.mu.RUnlock()
	if joined.conversations == nil {
		return nil, errNoConversationEvidence
	}
	return joined.conversations, nil
}

// joinTaskTitle: the title of a DAG task's spec, "" when the task is gone.
func joinTaskTitle(ctx context.Context, runID, taskID seam.OpaqueID) (string, error) {
	joined.mu.RLock()
	titles := joined.titles
	joined.mu.RUnlock()
	if titles == nil {
		return "", errNoTaskTitles
	}
	return titles.TaskTitle(ctx, runID, taskID)
}

// joinDispatchEvidence: the accepted record, accepted origin and endpoint of a
// dispatched operation.
func joinDispatchEvidence(ctx context.Context, op seam.OpaqueID) (seam.Accepted, *seam.AcceptedOrigin, seam.SurfaceEndpoint, error) {
	c, err := conversationEvidence()
	if err != nil {
		return seam.Accepted{}, nil, seam.SurfaceEndpoint{}, err
	}
	return c.AcceptedDispatchEvidence(ctx, op)
}

// joinToolStarted: whether the operation retains a tool.started frame for the
// tool call id.
func joinToolStarted(_ context.Context, op seam.OpaqueID, toolCallID string) (bool, error) {
	c, err := conversationEvidence()
	if err != nil {
		return false, err
	}
	return c.OperationToolStarted(op, toolCallID), nil
}

// joinWorkOriginSelection: the binding or route-model selection a work origin
// was accepted with.
func joinWorkOriginSelection(_ context.Context, origin seam.OpaqueID) (seam.WorkBindingIntent, *seam.RouteModelCoordinate, error) {
	c, err := conversationEvidence()
	if err != nil {
		return seam.WorkBindingIntent{}, nil, err
	}
	return c.WorkOriginSelection(origin)
}

// joinHeadRetained: whether the conversation still has exactly this head,
// generation and standing agent.
func joinHeadRetained(ctx context.Context, coordinate seam.ConversationCoordinate) (bool, error) {
	c, err := conversationEvidence()
	if err != nil {
		return false, err
	}
	return c.ConversationCoordinateCurrent(ctx, coordinate)
}
