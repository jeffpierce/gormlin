package message

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAdmissionFailureMaskedReceipt(t *testing.T) {
	var buf bytes.Buffer
	a := Authority{log: slog.New(slog.NewTextHandler(&buf, nil))}
	err := seam.TypedError{Code: "ERR-OTHER", Message: "denied Cookie: sid=madeUp"}
	got := a.admissionFailure(&dispatchJob{op: &opState{}}, err)
	if got.Code != err.Code || !strings.Contains(buf.String(), "denied") || !strings.Contains(buf.String(), "cause_bytes=") || strings.Contains(buf.String(), "madeUp") {
		t.Error("lost code, cause or leaked cookie")
	}
}
