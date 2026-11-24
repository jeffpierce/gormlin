package message

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Image refusal reasons are closed codes from the refusal vocabulary in
// internal/outcome/presentation_refusal.go, which words each one for the user.
const (
	reasonImageAttachmentLimit    = "image_attachment_limit"
	reasonImageObjectUnavailable  = "image_object_unavailable"
	reasonImageReferenceInvalid   = "image_reference_invalid"
	reasonImageStoreUnavailable   = "image_store_unavailable"
	reasonImageInputNotAccepted   = "image_input_not_accepted"
	reasonInvalidToolResultNested = "invalid_tool_result_history"
)

var errImageRequestBudget = errors.New("image request budget exceeded")

// imageRefusal is a named, pre-dispatch image refusal. Its DispatchCause
// carries the reason onto the typed error, the receipt (cause_reason), and the
// fixed user sentence. err is Gormlin-authored detail: counts, sizes, digests,
// never transcript or provider text. model, when set, is the selected model ID
// from Gormlin's own binding, named in the user sentence.
type imageRefusal struct {
	reason string
	model  string
	basis  string // why images are not sent to the model (outcome.ImageBasis*)
	err    error
}

func (e *imageRefusal) Error() string { return e.reason + ": " + e.err.Error() }

func (e *imageRefusal) Unwrap() error { return e.err }

func (e *imageRefusal) DispatchCause() seam.UnderlyingCause {
	return seam.UnderlyingCause{Source: "message.image_objects", Type: "request_refused",
		Reason: e.reason, Message: e.Error()}
}

func imageObjectUnavailable(ref objects.Ref, err error) error {
	return &imageRefusal{reason: reasonImageObjectUnavailable, err: fmt.Errorf("image %s: %w", ref.Digest, err)}
}

// invalidImageReference names a saved image block whose object reference,
// size, or media type cannot be resolved, so it can never be read.
func invalidImageReference(err error) error {
	return &imageRefusal{reason: reasonImageReferenceInvalid, err: err}
}

// imageStoreUnavailable names a composition fault: no object reader is wired,
// so no saved image can be read in this process.
func imageStoreUnavailable() error {
	return &imageRefusal{reason: reasonImageStoreUnavailable, err: errors.New("content object resolver unavailable")}
}

// imageInputFailure types a refused image input. A named refusal carries its
// reason as both the cause type (what an inbox chip shows) and cause_reason,
// and its fixed sentence as the message.
//
// The result is returned as the dispatch error too (joined with the cause), so
// the terminal record keeps this code and sentence instead of the generic
// pre-send refusal (dispatch_support.go preflightDispatchFailure).
func imageInputFailure(err error) seam.TypedError {
	code := seam.Code("ERR-IMAGE-OBJECT-UNAVAILABLE")
	message := "Gormlin could not prepare this conversation's images for the request. No request was sent. " +
		"Gormlin's log has the cause (search for \"message: image input refused\")."
	var refusal *imageRefusal
	named := errors.As(err, &refusal)
	if named && (refusal.reason == reasonImageAttachmentLimit || refusal.reason == reasonImageInputNotAccepted || refusal.reason == reasonPDFNotAccepted) {
		code = "ERR-INPUT-UNSUPPORTED"
	}
	cause := seam.UnderlyingCause{Source: "message.image_objects", Type: string(code), Message: err.Error()}
	if named {
		cause.Type, cause.Reason = refusal.reason, refusal.reason
		if fixed, ok := outcome.RefusalMessage(refusal.reason); ok {
			message = fixed
		}
		if refusal.reason == reasonImageInputNotAccepted && refusal.model != "" {
			message = outcome.ImageInputNotAcceptedMessage(placeholderModel(refusal.model), refusal.basis)
		}
	}
	return seam.TypedError{
		Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationUserAction, Message: message, UnderlyingCause: cause,
	}
}
