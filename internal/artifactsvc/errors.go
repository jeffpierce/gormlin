package artifactsvc

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/artifactpreview/office"
	"github.com/jeffpierce/gormlin/internal/artifactpreview/pdfsheet"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Typed failure codes returned to the page in ArtifactFailure.Code.
const (
	CodeNotFound    = "ERR-ARTIFACT-NOT-FOUND"
	CodeInvalid     = "ERR-ARTIFACT-INVALID"
	CodeObjectGone  = "ERR-ARTIFACT-OBJECT-MISSING"
	CodeObjectBad   = "ERR-ARTIFACT-OBJECT-UNREADABLE"
	CodeStore       = "ERR-ARTIFACT-STORE"
	CodeCursor      = "ERR-ARTIFACT-CURSOR"
	CodeOpenBlocked = "ERR-ARTIFACT-OPEN-BLOCKED"
	CodeOpenWrite   = "ERR-ARTIFACT-OPEN-WRITE"
	CodeOpenLaunch  = "ERR-ARTIFACT-OPEN-LAUNCH"
	CodeCancelled   = "ERR-PREVIEW-CANCELLED"
	CodeBusy        = "ERR-PREVIEW-BUSY"
	CodeWedged      = "ERR-PREVIEW-ENGINE-WEDGED"
	CodeDeadline    = "ERR-PREVIEW-DEADLINE"
	CodeWorking     = "ERR-PREVIEW-WORKING"
	CodePanic       = "ERR-PREVIEW-PANIC"
	CodeTooBig      = "ERR-PREVIEW-LIMIT"
	// CodePDFStartupFailed is a PDF renderer startup that failed. Startup is
	// once per process and its owner (pdfsheet) logs the failure at ERROR, so
	// this code is never counted again as an engine outage, here or in the page.
	CodePDFStartupFailed = "ERR-PREVIEW-PDF-STARTUP-FAILED"
	codeUnsupportedP     = "ERR-PREVIEW-UNSUPPORTED"
)

// PreviewError is a preview failure with its typed code, a sentence for the
// person and the underlying cause.
type PreviewError struct {
	Code    string
	Message string
	Cause   error
}

func (e *PreviewError) Error() string {
	if e.Cause == nil {
		return e.Code + ": " + e.Message
	}
	return e.Code + ": " + e.Cause.Error()
}
func (e *PreviewError) Unwrap() error { return e.Cause }

func newPreviewError(code, message string, cause error) *PreviewError {
	return &PreviewError{Code: code, Message: message, Cause: cause}
}

// fileCaused reports failures that are about the file, not the engine: the
// same bytes will fail the same way, and the engine itself answered.
func (e *PreviewError) fileCaused() bool {
	switch e.Code {
	case CodeBusy, CodeWedged, CodeDeadline, CodeWorking, CodePanic, CodeCancelled, CodeStore, CodeObjectBad:
		return false
	case "ERR-PREVIEW-PDF-ENGINE", "ERR-PREVIEW-PDF-STARTING", "ERR-PREVIEW-PDF-STARTUP", CodePDFStartupFailed, "ERR-PREVIEW-PDF-RENDER", "ERR-PREVIEW-PDF-ENCODE", "ERR-PREVIEW-PDF-CLOSE":
		return false
	}
	return strings.HasPrefix(e.Code, "ERR-PREVIEW-") || e.Code == CodeObjectGone
}

// asPreviewError maps whatever an engine returned onto a PreviewError. The
// predecessor engines carry their own typed codes (pdfsheet.Error,
// office.Error); those codes are kept verbatim.
func asPreviewError(err error) *PreviewError {
	var pe *PreviewError
	if errors.As(err, &pe) {
		return pe
	}
	var ps *pdfsheet.Error
	if errors.As(err, &ps) {
		return &PreviewError{Code: ps.Code, Message: friendly(ps.Code), Cause: ps.Cause}
	}
	var of *office.Error
	if errors.As(err, &of) {
		return &PreviewError{Code: of.Code, Message: friendly(of.Code), Cause: of.Cause}
	}
	if errors.Is(err, errUnsupported) {
		return &PreviewError{Code: codeUnsupportedP, Message: friendly(codeUnsupportedP), Cause: err}
	}
	return &PreviewError{Code: "ERR-PREVIEW-INTERNAL", Message: "The preview failed unexpectedly.", Cause: err}
}

var errUnsupported = errors.New("no preview for this format")

func friendly(code string) string {
	switch code {
	case "ERR-PREVIEW-UNSUPPORTED":
		return "This file format has no in-app preview. Open it in its own app or download it."
	case "ERR-PREVIEW-LIMIT", "ERR-PREVIEW-ARCHIVE-LIMIT", "ERR-PREVIEW-OUTPUT-LIMIT":
		return "This file is too large or too complex to preview. Open it in its own app or download it."
	case "ERR-PREVIEW-PDF-INVALID", "ERR-PREVIEW-XML-INVALID", "ERR-PREVIEW-ARCHIVE-INVALID", "ERR-PREVIEW-INVALID-INPUT":
		return "This file could not be read as the format it claims to be."
	case "ERR-PREVIEW-PDF-PAGE":
		return "That page does not exist in this PDF."
	case "ERR-PREVIEW-PDF-ENGINE", "ERR-PREVIEW-PDF-RENDER", "ERR-PREVIEW-PDF-ENCODE", "ERR-PREVIEW-PDF-CLOSE":
		return "The PDF renderer failed. You can still open or download the file."
	case "ERR-PREVIEW-PDF-STARTING":
		return "The PDF viewer is still starting. Try again in a moment, or open or download the file."
	case "ERR-PREVIEW-PDF-STARTUP":
		return "The PDF viewer did not finish starting. Open or download the file, or restart Gormlin to try again."
	case CodePDFStartupFailed:
		return "The PDF viewer couldn't start. Open or download the file, or restart Gormlin to try again."
	case "ERR-PREVIEW-DEADLINE":
		return "The preview took too long and was abandoned."
	case CodeWorking:
		return "This preview is still being made. Try again in a moment, or open or download the file."
	case "ERR-PREVIEW-OPTIONS":
		return "The preview options are not valid for this file."
	}
	return "The preview failed. You can still open or download the file."
}

// failure turns an error into the wire failure. Cause text is bounded and
// never contains file content: engine causes name the format and the limit.
func failure(err error) *seam.ArtifactFailure {
	pe := asPreviewError(err)
	out := &seam.ArtifactFailure{Code: pe.Code, Message: pe.Message}
	if pe.Cause != nil {
		out.Cause = clip(pe.Cause.Error(), 400)
	}
	return out
}

func failureOf(code, message string, cause error) *seam.ArtifactFailure {
	return failure(newPreviewError(code, message, cause))
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + fmt.Sprintf("...(%d bytes)", len(s))
}
