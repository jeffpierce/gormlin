package joblifecycle

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DeleteInArchiveMonth runs the normal operator delete with a placement check at commit.
func (s *Service) DeleteInArchiveMonth(ctx context.Context, id, by, month string) error {
	if !jobfiles.IsArchiveMonth(month) {
		return seam.TypedError{Code: seam.CodeJobInvalid, Message: "Choose a valid archive month."}
	}
	return s.deleteContext(ctx, id, by, nil, month, false)
}

func archiveJobKept(message string) error {
	return seam.TypedError{Code: seam.CodeArchiveDeleteKept, CauseType: seam.RefusalBusy, Message: message}
}

func archiveJobGone() error {
	return seam.TypedError{Code: seam.CodeArchiveItemGone, CauseType: seam.RefusalTargetNotFound, Message: "The archived job is already gone."}
}
