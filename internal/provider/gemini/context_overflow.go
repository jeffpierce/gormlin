package gemini

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Gemini rejects an over-long input with HTTP 400 INVALID_ARGUMENT, stating
// both numbers in the error message, in one of two wordings:
//
//	"The input token count (1234567) exceeds the maximum number of tokens
//	 allowed (1048576)."
//	"Unable to submit request because the input token count is 32825 but model
//	 only supports up to 32768. Reduce the input token count and try again. ..."
//
// The stated maximum can be a serving limit below the documented window, so
// it is the number recovery must honor. A growing conversation with inline
// media also reaches the request byte limit, a 400 INVALID_ARGUMENT
// "Request payload size exceeds the limit: 20971520 bytes."; it carries no
// token numbers. Every other 400, including other token caps, is not an
// overflow.
const overflowErrorLimit = 16 << 10

var (
	geminiRequestedPattern = regexp.MustCompile(`(?i)input token count (?:is )?\(?([0-9][0-9,]*)\)?`)
	geminiLimitPatterns    = []*regexp.Regexp{
		regexp.MustCompile(`(?i)maximum number of tokens allowed \(?([0-9][0-9,]*)\)?`),
		regexp.MustCompile(`(?i)only supports up to ([0-9][0-9,]*)`),
	}
)

// readContextOverflow reads a bounded error prefix, drains the rest, and
// reports a context-window rejection. The message text never leaves here.
func readContextOverflow(body io.Reader, status int) (seam.ContextOverflow, bool) {
	raw, _ := io.ReadAll(io.LimitReader(body, overflowErrorLimit))
	_ = drainBounded(body)
	if status != http.StatusBadRequest {
		return seam.ContextOverflow{}, false
	}
	var wire struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &wire) != nil || wire.Error.Status != "INVALID_ARGUMENT" {
		return seam.ContextOverflow{}, false
	}
	lower := strings.ToLower(wire.Error.Message)
	if strings.Contains(lower, "request payload size exceeds the limit") {
		return seam.ContextOverflow{Provider: "gemini", ProviderCode: "request_payload_size_exceeded", LimitKind: seam.OverflowKindRequestBytes}, true
	}
	if !strings.Contains(lower, "input token count") ||
		!(strings.Contains(lower, "exceeds the maximum number of tokens") || strings.Contains(lower, "only supports up to")) {
		return seam.ContextOverflow{}, false
	}
	overflow := seam.ContextOverflow{Provider: "gemini", ProviderCode: "input_token_count_exceeded",
		LimitTokens:     provider.StatedTokens(wire.Error.Message, geminiLimitPatterns...),
		RequestedTokens: provider.StatedTokens(wire.Error.Message, geminiRequestedPattern)}
	if overflow.LimitTokens != nil {
		overflow.LimitSource = seam.OverflowLimitFromError
	}
	return overflow, true
}

// overflowOutcome attaches the one typed context-overflow error to the
// already-framed failed outcome.
func (a *Adapter) overflowOutcome(req seam.DispatchRequest, out seam.DispatchOutcome, overflow seam.ContextOverflow, rejectErr error) (seam.DispatchOutcome, error) {
	source := "gemini.generateContent"
	if len(out.Evidence) > 0 {
		source = out.Evidence[0].Source
	}
	typed := provider.ContextOverflowError(source, "Gemini", req.Binding.VendorModelID, overflow)
	if len(out.Evidence) > 0 {
		out.Evidence[0].ProviderErrorCode = overflow.ProviderCode
		typed.UnderlyingCause.ProviderStatus, typed.UnderlyingCause.ProviderRequestID = out.Evidence[0].ProviderStatus, out.Evidence[0].ProviderRequestID
	}
	out.Failure = &typed
	limit, requested := any(nil), any(nil)
	if overflow.LimitTokens != nil {
		limit = *overflow.LimitTokens
	}
	if overflow.RequestedTokens != nil {
		requested = *overflow.RequestedTokens
	}
	a.log.Info("gemini: context overflow classified", "receipt", true, "operation_id", req.Command.OperationID,
		"model", req.Binding.VendorModelID, "provider_code", overflow.ProviderCode, "limit_kind", overflow.LimitKind,
		"limit_tokens", limit, "requested_tokens", requested)
	return out, errors.Join(typed, rejectErr)
}

// drainBounded discards at most one record's worth of a body the caller has
// finished classifying.
func drainBounded(r io.Reader) error { _, err := io.CopyN(io.Discard, r, maxRecordBytes); return err }
