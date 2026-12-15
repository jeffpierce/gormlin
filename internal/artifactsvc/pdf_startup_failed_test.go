package artifactsvc

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/artifactpreview/pdfsheet"
)

// A PDF renderer startup that failed is reported once, at ERROR, by the
// startup owner (pdfsheet). Its waiters get ERR-PREVIEW-PDF-STARTUP-FAILED: a
// plain sentence for the person, never cached as the file's fault, and never
// counted toward an engine outage, so the one failure doesn't page twice. A
// render that fails after a good startup is still an engine failure.
func TestPDFStartupFailureIsTheOwnersReportNotAnOutage(t *testing.T) {
	failed := &pdfsheet.Error{Code: "ERR-PREVIEW-PDF-STARTUP-FAILED", Cause: errors.New("wasm compile: bad module")}
	pe := asPreviewError(failed)
	if pe.Message != "The PDF viewer couldn't start. Open or download the file, or restart Gormlin to try again." {
		t.Fatalf("message for a failed startup: %q", pe.Message)
	}
	if pe.fileCaused() {
		t.Fatal("a failed startup was taken as the file's fault (it would be cached against the file)")
	}
	if code, bad := engineFailure(failed); bad {
		t.Fatalf("a failed startup counted toward an engine outage as %s; its owner already reported it", code)
	}
	if code, bad := engineFailure(&pdfsheet.Error{Code: "ERR-PREVIEW-PDF-ENGINE", Cause: errors.New("instance")}); !bad || code != "ERR-PREVIEW-PDF-ENGINE" {
		t.Fatalf("an engine failure after startup stopped counting: %q %v", code, bad)
	}
}
