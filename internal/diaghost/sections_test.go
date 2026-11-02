package diaghost

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A section is either its typed field or a named entry in section_errors,
// never both: the wire has no value-or-error union.
func TestReadHostDiagnostics_SectionOrError(t *testing.T) {
	service := New(diag.NewRing(), "s", "")
	if err := service.RegisterSession(func(context.Context) (seam.HostSessionDiagnostics, error) {
		return seam.HostSessionDiagnostics{SessionID: "s", SessionMode: "auto"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.RegisterStorage(func(context.Context) (seam.HostStorageDiagnostics, error) {
		return seam.HostStorageDiagnostics{}, errors.New("disk gone token=abc")
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.RegisterSession(func(context.Context) (seam.HostSessionDiagnostics, error) {
		return seam.HostSessionDiagnostics{}, nil
	}); err == nil {
		t.Fatal("a second owner for session must be refused")
	}
	reply, err := service.ReadHostDiagnostics(context.Background(), seam.HostDiagnosticsRequest{
		Sections: []seam.HostDiagnosticsSection{seam.DiagnosticsSession, seam.DiagnosticsStorage, seam.DiagnosticsMetrics}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(reply)
	text := string(raw)
	if reply.Session == nil || reply.Storage != nil || reply.Metrics != nil {
		t.Fatalf("wrong sections present: %s", text)
	}
	if got := reply.SectionErrors[seam.DiagnosticsStorage].Message; !strings.Contains(got, "[REDACTED]") || strings.Contains(got, "abc") {
		t.Fatalf("storage failure must be named and redacted, got %q", got)
	}
	if reply.SectionErrors[seam.DiagnosticsMetrics].Code != "diagnostic_source_unavailable" {
		t.Fatalf("an unregistered section must be named in section_errors: %s", text)
	}
}
