package credentialauthority

import (
	"context"
)

type storedSource struct{ SourceRecord }
type storedReference struct {
	ReferenceID, AccountID, SourceID, State string
	Enabled                                 bool
	Revision, ResolverRevision              int64
	Generation                              *int64
}
type storedGrant struct {
	Grant
	Revision int64
}

func sameGenerationPointer(left, right *int64) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func incrementRevision(value int64) (int64, error) {
	if value < 0 || value == 9223372036854775807 {
		return 0, storageFailure("revision_overflow")
	}
	return value + 1, nil
}

func sourceExists(_ context.Context, st *credState, id string) (bool, error) {
	_, err := st.source(id)
	return err == nil, nil
}

func readSource(_ context.Context, st *credState, id string) (SourceRecord, error) {
	return st.source(id)
}

func readReference(_ context.Context, st *credState, id string) (storedReference, error) {
	return st.reference(id)
}

func readGrant(_ context.Context, st *credState, referenceID, routeInstanceID string, mode string) (storedGrant, error) {
	return st.grant(referenceID, routeInstanceID, mode)
}

func readGeneration(_ context.Context, st *credState, referenceID string, generation int64) (*generationRow, error) {
	return st.generation(referenceID, generation)
}
