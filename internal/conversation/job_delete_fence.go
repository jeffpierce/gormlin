package conversation

import (
	"context"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ProtectJobResultForDeletion rechecks the exact committed original result
// while holding every conversation in its current successor chain. The caller
// must release immediately after the final job compare/delete and before
// invoking owners or state-change observers. No lease is held on error.
func (s *Store) ProtectJobResultForDeletion(ctx context.Context, jobs *jobfiles.Store, record seam.JobResultOutboxRecord) (func(), error) {
	if s == nil || s.homes == nil || jobs == nil || s.homes.Jobs != jobs {
		return nil, fmt.Errorf("conversation and job lifecycle do not share the same homes authority")
	}
	_, chain, err := s.jobResultChain(ctx, record.Result.Parent.Conversation)
	if err != nil {
		return nil, fmt.Errorf("discover original result lineage: %w", err)
	}
	ids := make([]string, len(chain))
	for i, id := range chain {
		ids[i] = string(id)
	}
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, ids...)
	if err != nil {
		return nil, fmt.Errorf("protect original result lineage: %w", err)
	}
	_, current, err := s.jobResultChain(ctx, record.Result.Parent.Conversation)
	if err != nil || !reflect.DeepEqual(chain, current) {
		lease.Release()
		if err != nil {
			return nil, fmt.Errorf("recheck original result lineage: %w", err)
		}
		return nil, fmt.Errorf("original result lineage changed while deletion was checked; retry")
	}
	if err = s.VerifyJobResultPreserved(ctx, record); err != nil {
		lease.Release()
		return nil, fmt.Errorf("recheck original committed result: %w", err)
	}
	if err = ctx.Err(); err != nil {
		lease.Release()
		return nil, err
	}
	return lease.Release, nil
}
