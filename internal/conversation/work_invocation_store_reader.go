package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// StoreBoundWorkInvocationReader is a caller-owned transaction that can prove
// it belongs to the ledger opened by a conversation Store.
type StoreBoundWorkInvocationReader interface {
	WorkInvocationReader
	BelongsTo(*homes.Homes) bool
}

// ReadQualifiedWorkInvocationTx uses this Store's transcript authority while
// retaining transaction ownership at the call boundary.
func (s *Store) ReadQualifiedWorkInvocationTx(ctx context.Context, producer seam.WorkProducerIdentity, origin, operation seam.OpaqueID) (QualifiedWorkInvocation, error) {
	if !s.ownsWorkInvocationReader() {
		return QualifiedWorkInvocation{}, errors.New("conversation: qualified invocation transaction is outside this store")
	}
	return ReadQualifiedWorkInvocationTx(ctx, producer, origin, operation, s.transcriptFiles)
}

// ReadLatestQualifiedWorkInvocationTx uses this Store's transcript authority
// for the latest retained invocation in the caller's exact ledger snapshot.
func (s *Store) ReadLatestQualifiedWorkInvocationTx(ctx context.Context, producer seam.WorkProducerIdentity, origin seam.OpaqueID) (QualifiedWorkInvocation, error) {
	if !s.ownsWorkInvocationReader() {
		return QualifiedWorkInvocation{}, errors.New("conversation: latest qualified invocation transaction is outside this store")
	}
	return ReadLatestQualifiedWorkInvocationTx(ctx, producer, origin, s.transcriptFiles)
}

func (s *Store) ownsWorkInvocationReader() bool {
	return s != nil && s.ledger != nil
}
