package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recoverJobProducer gives back a detached job's saved producer and parent.
// The job file is the record; nothing is read back or compared against it.
func (s *Store) recoverJobProducer(ctx context.Context, producer seam.JobProducer, parent seam.JobParent, _ bool, _ ...seam.JobTarget) (seam.JobProducer, seam.JobParent, error) {
	if err := ctx.Err(); err != nil {
		return seam.JobProducer{}, seam.JobParent{}, err
	}
	return producer, parent, nil
}
