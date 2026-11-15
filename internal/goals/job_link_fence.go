package goals

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// beginCommandJobLink makes an exact retained attempt and its goal link one
// owner operation for deletion verification. It deliberately keeps no lock
// across goal writes or their notification callbacks.
func (s *Store) beginCommandJobLink(ctx context.Context, target seam.JobTarget) (func(), error) {
	files, err := s.jobs()
	if err != nil || files == nil {
		return nil, fmt.Errorf("goal job link: jobs authority unavailable: %v", err)
	}
	finish, err := files.BeginOwnerOperation(ctx, string(target.JobID))
	if err != nil {
		return nil, err
	}
	job, _, err := files.ReadRetained(string(target.JobID))
	if err != nil {
		finish()
		return nil, fmt.Errorf("goal job link: retained command job %s unavailable: %w", target.JobID, err)
	}
	var body struct {
		Record seam.JobRecord `json:"record"`
	}
	if err = json.Unmarshal(job.Body, &body); err != nil || job.Kind != "command" || body.Record.JobTarget != target {
		finish()
		return nil, fmt.Errorf("goal job link: retained command job %s does not match attempt %s", target.JobID, target.JobAttemptID)
	}
	if err = ctx.Err(); err != nil {
		finish()
		return nil, err
	}
	return finish, nil
}
