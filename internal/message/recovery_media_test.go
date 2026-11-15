package message

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
	"testing"
)

type recoveryMediaReaderSpy struct {
	received  seam.ModelMediaStore
	oldCalled bool
}

func (s *recoveryMediaReaderSpy) ReadCompleted(context.Context, seam.SavedProviderAttempt, seam.CredentialHandle) seam.RecoveredProviderResponse {
	s.oldCalled = true
	return seam.RecoveredProviderResponse{}
}
func (s *recoveryMediaReaderSpy) ReadCompletedWithMedia(_ context.Context, _ seam.SavedProviderAttempt, _ seam.CredentialHandle, media seam.ModelMediaStore) seam.RecoveredProviderResponse {
	s.received = media
	return seam.RecoveredProviderResponse{Complete: true}
}
func TestRecoveryMediaReaderJoinObservation(t *testing.T) {
	a := &Authority{log: slog.Default()}
	spy := &recoveryMediaReaderSpy{}
	out := a.readCompletedRecovery(context.Background(), spy, seam.SavedProviderAttempt{OperationID: "synthetic"}, nil)
	if !out.Complete || spy.oldCalled || spy.received == nil {
		t.Fatal("optional media reader not bound to host store")
	}
	store, ok := spy.received.(*generatedMediaStore)
	if !ok || store.writer != a.mediaObjects || store.job != nil {
		t.Fatal("recovery did not use actual host media-store authority")
	}
}
