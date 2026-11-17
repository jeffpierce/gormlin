package conversation

import (
	"context"
	"hash/fnv"
	"log/slog"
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

// mutateConversationChoice serializes initial cache population, merge,
// durable append and cache publication as one conversation transaction.
// The callback returns false when the existing state must be kept.
func mutateConversationChoice(ctx context.Context, id seam.OpaqueID,
	mutate func(liveModelChoice, bool) (liveModelChoice, bool)) (liveModelChoice, liveModelChoice, bool, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	release, err := acquireChoiceTransaction(ctx, id)
	if err != nil {
		return liveModelChoice{}, liveModelChoice{}, false, err
	}
	defer release()
	return mutateConversationChoiceAlreadyLocked(ctx, id, mutate)
}

// The caller owns this conversation's choice transaction and arranges its
// outer notification scope. Archive orders this transaction before the
// conversation lifecycle lease; callers must not reacquire the shard.
func mutateConversationChoiceAlreadyLocked(ctx context.Context, id seam.OpaqueID,
	mutate func(liveModelChoice, bool) (liveModelChoice, bool)) (liveModelChoice, liveModelChoice, bool, error) {
	prior, found, err := loadConversationChoiceLocked(ctx, id)
	if err != nil {
		return liveModelChoice{}, liveModelChoice{}, false, err
	}
	next, changed := mutate(cloneLiveModelChoice(prior), found)
	if !changed {
		return prior, prior, false, nil
	}
	// The saved revision only orders this conversation's own choice lines; a
	// negative one read from a damaged line restarts the count.
	next.revision = max(prior.revision, 0) + 1
	if err := storeConversationChoiceLocked(ctx, id, next); err != nil {
		return prior, liveModelChoice{}, false, err
	}
	return prior, cloneLiveModelChoice(next), true, nil
}
