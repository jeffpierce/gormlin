package conversation

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetWorkerRosterDAGRunReader installs the DAG owner's retained lookup before
// publishing the roster route. The producer opener remains the live authority.
func (s *Store) SetWorkerRosterDAGRunReader(read func(context.Context, seam.WorkProducerIdentity) (seam.WorkerRosterRunStatus, error)) {
	s.workerRosterDAGRun = read
}

var rosterRunGoneNoted sync.Map // data root and run ID -> missing receipt already logged

func (s *Store) projectRosterDAGRun(ctx context.Context, row *seam.WorkerRosterRow, rec childOriginRecord, openErr error,
	scanned map[seam.OpaqueID]jobfiles.Job, trace *rosterTrace, checked map[seam.WorkProducerIdentity]seam.WorkerRosterRunStatus) (bool, error) {
	identity := rec.Admission.Producer
	if identity.Kind != seam.DAGRunWorkProducerKind {
		return false, nil
	}
	withIDs := func(err error) error {
		return fmt.Errorf("Jobs run %s for work origin %s: %w", identity.ResourceID, row.WorkOriginID, err)
	}
	var typed seam.TypedError
	if s.workerRosterDAGRun == nil || !errors.As(openErr, &typed) || typed.Code != seam.CodeDAGInvalid ||
		typed.UnderlyingCause.Source != "internal/dag" || typed.UnderlyingCause.Type != "run_missing" {
		return false, withIDs(openErr)
	}
	status, seen := checked[identity]
	if !seen {
		var err error
		status, err = s.workerRosterDAGRun(ctx, identity)
		if err != nil {
			return false, withIDs(err)
		}
		checked[identity] = status
	}
	if err := s.projectRosterJob(row, scanned, trace); err != nil {
		return false, withIDs(err)
	}
	row.RunStatus = status
	if status == seam.WorkerRosterRunGone {
		row.Title = rec.Command.Title
		key := s.homes.Files.Root() + "\x00" + string(identity.ResourceID)
		if _, seen := rosterRunGoneNoted.LoadOrStore(key, struct{}{}); !seen {
			s.log.Info("conversation: worker roster Jobs run is gone", "module", string(seam.ModuleConversation), "receipt", true,
				"run_id", identity.ResourceID, "work_origin_id", row.WorkOriginID, "code", typed.Code,
				"cause_source", typed.UnderlyingCause.Source, "cause_type", typed.UnderlyingCause.Type, "cause", typed.Message,
				"effect", "row shown from its child assignment")
		}
	}
	return true, nil
}
