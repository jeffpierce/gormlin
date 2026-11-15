package conversation

import (
	"context"
	"hash/fnv"
	"log/slog"
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Fixed shards bound synchronization memory independently of conversation
// count. Waiting is cancellable; no Store or live-state mutex is held while
// waiting for a shard or doing transcript I/O.
var choiceTransactions struct {
	once   sync.Once
	gates  [256]chan struct{}
	queued [256]atomic.Int32
}

var _ seam.ConversationModelChoiceAttachmentValidator = (*Store)(nil)

func choiceTransactionShard(id seam.OpaqueID) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return h.Sum32() % uint32(len(choiceTransactions.gates))
}

func acquireChoiceTransaction(ctx context.Context, id seam.OpaqueID) (func(), error) {
	choiceTransactions.once.Do(func() {
		for i := range choiceTransactions.gates {
			choiceTransactions.gates[i] = make(chan struct{}, 1)
		}
	})
	shard := choiceTransactionShard(id)
	gate := choiceTransactions.gates[shard]
	start := time.Now()
	depth := choiceTransactions.queued[shard].Add(1)
	defer choiceTransactions.queued[shard].Add(-1)
	select {
	case gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-gate
			return nil, err
		}
		slog.Default().Debug("conversation.model_choice.transaction", "module", "conversation", "conversation_id", id,
			"wait_ms", time.Since(start).Milliseconds(), "queue_depth", depth, "outcome", "admitted")
		return func() { <-gate }, nil
	case <-ctx.Done():
		slog.Default().Debug("conversation.model_choice.transaction", "module", "conversation", "conversation_id", id,
			"wait_ms", time.Since(start).Milliseconds(), "queue_depth", depth, "outcome", "cancelled", "cause", ctx.Err())
		return nil, ctx.Err()
	}
}

// Endpoint shutdown owns every affected conversation shard in stable order.
// Hash collisions are deduplicated so an endpoint cannot lock itself out.
func acquireChoiceTransactions(ctx context.Context, ids []seam.OpaqueID) (func(), error) {
	unique := make(map[uint32]seam.OpaqueID)
	for _, id := range ids {
		unique[choiceTransactionShard(id)] = id
	}
	ordered := make([]int, 0, len(unique))
	for shard := range unique {
		ordered = append(ordered, int(shard))
	}
	sort.Ints(ordered)
	releases := make([]func(), 0, len(ordered))
	for _, shard := range ordered {
		release, err := acquireChoiceTransaction(ctx, unique[uint32(shard)])
		if err != nil {
			for i := len(releases) - 1; i >= 0; i-- {
				releases[i]()
			}
			return nil, err
		}
		releases = append(releases, release)
	}
	return func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}, nil
}

func cloneLiveModelChoice(choice liveModelChoice) liveModelChoice {
	if choice.route != nil {
		choice.route = routeModelIntentPointer(*choice.route)
	}
	return choice
}

// validateChoiceAttachment qualifies the host-stamped endpoint and exact
// conversation together. The choice command has no attachment revision, so
// this is an admission check, not a fence against a later detach.
func validateChoiceAttachment(ctx context.Context, attachmentID seam.OpaqueID, revision int64, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	live.mu.Lock()
	attachment, found := live.attachments[attachmentID]
	registered, endpointFound := live.endpoints[endpoint.EndpointID]
	cause := ""
	switch {
	case !found || attachment == nil:
		cause = "attachment_missing"
	case attachment.Closed:
		cause = "attachment_closed"
	case revision <= 0 || attachment.Revision != revision:
		cause = "attachment_revision_mismatch"
	case conversationID == "" || attachment.ConversationID != conversationID:
		cause = "conversation_mismatch"
	case attachment.EndpointID != endpoint.EndpointID:
		cause = "endpoint_mismatch"
	case !endpointFound || registered == nil || registered.closed || registered.closing || registered.endpoint != endpoint:
		cause = "endpoint_unavailable_or_mismatched"
	}
	live.mu.Unlock()
	if cause != "" {
		slog.Default().Warn("conversation.model_choice.attachment_refused", "module", "conversation",
			"conversation_id", conversationID, "endpoint_id", endpoint.EndpointID, "attachment_id", attachmentID,
			"cause", cause, "effect", "choice unchanged")
		return catalogError(seam.CodeAttachmentStale, "model_choice_attachment_mismatch", "The model choice requires an open attachment to this conversation on this host.")
	}
	return nil
}

func (s *Store) ValidateModelChoiceAttachment(ctx context.Context, coordinate seam.AttachmentCoordinate) error {
	release, err := acquireChoiceTransaction(ctx, coordinate.ConversationID)
	if err != nil {
		return err
	}
	defer release()
	return validateChoiceAttachment(ctx, coordinate.AttachmentID, coordinate.AttachmentRevision, coordinate.Endpoint, coordinate.ConversationID)
}

// mutateConversationChoice serializes initial cache population, merge,
// durable append and cache publication as one conversation transaction.
// The callback returns false when the existing state must be kept.
func mutateConversationChoice(ctx context.Context, id seam.OpaqueID,
	mutate func(liveModelChoice, bool) (liveModelChoice, bool)) (liveModelChoice, liveModelChoice, bool, error) {
	return mutateConversationChoiceQualified(ctx, id, nil, mutate)
}

func mutateConversationChoiceQualified(ctx context.Context, id seam.OpaqueID, qualify func() error,
	mutate func(liveModelChoice, bool) (liveModelChoice, bool)) (liveModelChoice, liveModelChoice, bool, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	release, err := acquireChoiceTransaction(ctx, id)
	if err != nil {
		return liveModelChoice{}, liveModelChoice{}, false, err
	}
	defer release()
	return mutateConversationChoiceAlreadyLocked(ctx, id, qualify, mutate)
}

// The caller owns this conversation's choice transaction and arranges its
// outer notification scope. Archive orders this transaction before the
// conversation lifecycle lease; callers must not reacquire the shard.
func mutateConversationChoiceAlreadyLocked(ctx context.Context, id seam.OpaqueID, qualify func() error,
	mutate func(liveModelChoice, bool) (liveModelChoice, bool)) (liveModelChoice, liveModelChoice, bool, error) {
	if qualify != nil {
		if err := qualify(); err != nil {
			return liveModelChoice{}, liveModelChoice{}, false, err
		}
	}
	prior, found, err := loadConversationChoiceLocked(ctx, id)
	if err != nil {
		return liveModelChoice{}, liveModelChoice{}, false, err
	}
	next, changed := mutate(cloneLiveModelChoice(prior), found)
	if !changed {
		return prior, prior, false, nil
	}
	if prior.revision < 0 || prior.revision == math.MaxInt64 {
		return prior, liveModelChoice{}, false, catalogError(seam.CodeConversationActionConflict, "model_choice_revision_exhausted", "The conversation model choice revision cannot advance.")
	}
	next.revision = prior.revision + 1
	if err := storeConversationChoiceLocked(ctx, id, next); err != nil {
		return prior, liveModelChoice{}, false, err
	}
	return prior, cloneLiveModelChoice(next), true, nil
}
