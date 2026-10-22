package codex

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNativeCompactionIntentMustPersistBeforeRPC(t *testing.T) {
	sent, outcome := false, ""
	failure := errors.New("store unavailable")
	callbacks := &seam.NativeContextCompactionCallbacks{
		BeforeIssue: func(context.Context, seam.ContinuationDecision) error { return failure },
		Refused:     func(context.Context, seam.UnderlyingCause) error { outcome = "refused"; return nil },
		Unknown:     func(context.Context, seam.UnderlyingCause) error { outcome = "unknown"; return nil },
	}
	err := issueNativeCompaction(context.Background(), callbacks, seam.ContinuationDecision{Mode: seam.ContinuationResume}, func() error {
		sent = true
		return nil
	})
	if err == nil || sent || outcome != "" {
		t.Fatalf("intent persistence failure crossed provider effect boundary: sent=%v outcome=%q err=%v", sent, outcome, err)
	}
}

func TestNativeCompactionDistinguishesDefinitiveRefusalFromUnknown(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		state string
	}{
		{name: "definitive refusal", err: &appserver.CapturedAuthError{Cause: "request_rejected", Code: -32601}, state: "refused_no_effect"},
		{name: "transport uncertainty", err: errors.New("connection lost"), state: "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := ""
			callbacks := &seam.NativeContextCompactionCallbacks{
				BeforeIssue: func(context.Context, seam.ContinuationDecision) error { return nil },
				Refused:     func(context.Context, seam.UnderlyingCause) error { state = seam.NativeCompactionRefused; return nil },
				Unknown:     func(context.Context, seam.UnderlyingCause) error { state = seam.NativeCompactionUnknown; return nil },
			}
			if err := issueNativeCompaction(context.Background(), callbacks, seam.ContinuationDecision{Mode: seam.ContinuationResume}, func() error { return tc.err }); err == nil {
				t.Fatal("RPC failure was hidden")
			}
			if state != tc.state {
				t.Fatalf("outcome=%q want %q", state, tc.state)
			}
		})
	}
}
