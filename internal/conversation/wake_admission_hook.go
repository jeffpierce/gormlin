package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// WakeAdmissionCommitHook joins host-owned durable metadata to the generated
// wake identity before its inbox item and work receipt become observable.
// Returning an error rolls the whole admission back.
type WakeAdmissionCommitHook func(context.Context, *ledger.WriteTx, seam.WakeAdmission) error
