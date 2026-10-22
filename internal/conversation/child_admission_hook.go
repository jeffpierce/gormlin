package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildAdmissionCommitHook links host-owned metadata to the generated child
// origin before its enrollment becomes visible to the work executor.
// Returning an error rolls the child admission and enrollment back together.
type ChildAdmissionCommitHook func(context.Context, *ledger.WriteTx, seam.ChildAdmission) error
