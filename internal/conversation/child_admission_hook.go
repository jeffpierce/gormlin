package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildAdmissionCommitHook joins metadata before executable enrollment. A
// failure retains the exact non-executable child; it never rolls back a link
// another owner may already have observed. NotEnrolled settles that exact link.
type ChildAdmissionCommitHook struct {
	Link        func(context.Context, seam.ChildAdmission) error
	NotEnrolled func(context.Context, seam.ChildAdmission) error
	Activate    func(context.Context, seam.ChildAdmission, func() error) error
}
