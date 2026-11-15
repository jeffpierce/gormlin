package toolface

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/palace"
	"sync/atomic"
)

type hookFaceKey struct{}

func withHookFace(ctx context.Context, face string) context.Context {
	return context.WithValue(ctx, hookFaceKey{}, face)
}
func hookFaceFrom(ctx context.Context) string {
	face, _ := ctx.Value(hookFaceKey{}).(string)
	return face
}

var hookOperation atomic.Uint64

func nextHookOperation() uint64 { return hookOperation.Add(1) }

type hookHitIdentity struct {
	Database          string          `json:"database"`
	ID                int64           `json:"id"`
	Arm               palace.WhiffArm `json:"arm"`
	MatchedFieldCount int             `json:"matched_field_count"`
}

func hookIdentities(hits []palace.WhiffRenderedHit) []hookHitIdentity {
	identities := make([]hookHitIdentity, 0, len(hits))
	for _, hit := range hits {
		identities = append(identities, hookHitIdentity{hit.Database, hit.MemoryID, hit.Arm, len(hit.MatchedFields)})
	}
	return identities
}
