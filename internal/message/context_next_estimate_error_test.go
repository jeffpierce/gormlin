package message

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type estimateProjectionFailureStore struct {
	*fakeStore
	coordinate seam.ConversationCoordinate
	err        error
}

func (s estimateProjectionFailureStore) ReadConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error) {
	return s.coordinate, nil
}

func (s estimateProjectionFailureStore) ReadContextCheckpointProjection(context.Context, seam.ConversationCoordinate) (*seam.ContextCheckpoint, error) {
	return nil, s.err
}

func TestNextRequestEstimatePreservesCheckpointCoordinateChange(t *testing.T) {
	coordinate := seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent", HeadID: "head", Generation: 4}
	want := seam.ContextRequestEstimateUnavailableError{Reason: seam.ContextEstimateCoordinateChanged}
	store := estimateProjectionFailureStore{fakeStore: newFakeStore(), coordinate: coordinate, err: want}
	a := &Authority{store: store, log: slog.Default(), readAdmissionConfig: func(context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
		return seam.ConfigRevisionString("1"), seam.GeneralSettings{ContextCompaction: seam.DefaultContextCompactionSettings()}, nil
	}}
	target := seam.ContextWindowTarget{ConversationID: coordinate.ConversationID, Binding: &seam.BindingCoordinate{
		ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type",
		VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary,
	}}
	_, err := a.EstimateNextRequest(context.Background(), target)
	var got seam.ContextRequestEstimateUnavailableError
	if !errors.As(err, &got) || got.Reason != seam.ContextEstimateCoordinateChanged {
		t.Fatalf("estimate error = %v, want checkpoint coordinate_changed", err)
	}
}
