package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const providerEnrollmentPayloadLimit = 16 << 10
const providerEnrollmentCredentialRefreshMessage = "The selected subscription account needs a credential refresh. Refresh it in the owning vendor app, then Retry same enrollment."
const providerEnrollmentNativeUnavailableMessage = "The selected Codex executable is unavailable. Restore or install it at the exact recorded path, then Retry same enrollment. To choose a different path, read current provider state and clear the retained request first."
const providerEnrollmentNativeMismatchMessage = "This host has already prepared a different Codex executable. Existing work keeps its original executable. Use that same path, or restart Gormlin before preparing a different executable when no enabled Codex route conflicts."

func init() {
	schemaTable[KindCommand][seam.ProviderEnrollmentSchema] = struct{}{}
	schemaTable[KindReply][seam.ProviderEnrollmentSchema] = struct{}{}
}

func (r *Router) routeProviderEnrollment(env Envelope, deps Deps, log *slog.Logger) {
	if env.Kind != KindCommand {
		r.replyError(env, CodeBridgeUnknownSchema, "Provider enrollment requires a command.", log)
		return
	}
	if deps.EnrollmentAdmin == nil || deps.Lanes == nil || deps.Endpoint == nil || !validEndpoint(*deps.Endpoint) {
		r.replyError(env, seam.CodeRouteUnavailable, "Provider enrollment is unavailable for this host endpoint.", log)
		return
	}
	request, err := decodeProviderEnrollment(env.Payload)
	if err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "Provider enrollment request is not valid. Keep the exact command and request for correction.", log)
		return
	}
	endpoint := *deps.Endpoint
	job := func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
		reply, callErr := deps.EnrollmentAdmin.EnrollProvider(ctx, request, endpoint)
		if callErr != nil {
			code, message := providerEnrollmentError(callErr)
			log.Warn("provider enrollment unavailable", "module", "config", "receipt", true,
				"command_id", request.CommandID, "route_id", request.RouteInstanceID,
				"expected_revision", request.ExpectedRevision, "code", code, "cause_type", providerEnrollmentCause(callErr))
			r.replyTypedError(env, callErr, code, message, log)
			return
		}
		if reply.SchemaVersion != seam.ProviderEnrollmentSchema ||
			reply.CommandID != request.CommandID || reply.ReceiptID == "" || reply.ResultingRevision == 0 ||
			reply.AccountID != request.AccountID || reply.RouteInstanceID != request.RouteInstanceID ||
			reply.ModelBindingID != request.ModelBindingID || reply.CredentialReferenceID != request.CredentialReferenceID ||
			reply.Topology.SchemaVersion != seam.ProviderTopologySchema {
			r.replyError(env, seam.CodeRouteUnavailable, "Provider enrollment returned no confirmed receipt. Keep the exact command and request for retry or readback.", log)
			return
		}
		kind, payload := Outbound(KindReply, seam.ProviderEnrollmentSchema, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	}
	if ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, job); !ok {
		r.replyRejection(env, rejection, log)
	}
}

func decodeProviderEnrollment(raw json.RawMessage) (seam.ProviderEnrollment, error) {
	var request seam.ProviderEnrollment
	if len(raw) == 0 || len(raw) > providerEnrollmentPayloadLimit {
		return request, errors.New("payload_size")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return request, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return request, errors.New("trailing_json")
	}
	if request.CommandID == "" || request.ExpectedRevision == 0 {
		return request, errors.New("coordinate_invalid")
	}
	for _, value := range []string{string(request.CommandID), request.RouteTypeID, request.AccountID, request.AccountLabel,
		request.AccountPurpose, request.BillingLaneID, request.BillingLaneLabel, request.RouteInstanceID, request.RouteLabel,
		request.CredentialSourceID, request.CredentialReferenceID, request.ModelBindingID, request.VendorModelID, request.BindingLabel} {
		if !enrollmentText(value, 256, true) {
			return request, errors.New("text_bounds")
		}
	}
	// CredentialSourceKind is host-only: it is set internally on the
	// onboarding Activate path, not accepted from the bridge's untrusted
	// edge. Bound the field set here rather than relying solely on
	// ValidateProviderEnrollment downstream.
	if request.CredentialSourceKind != "" {
		return request, errors.New("credential_source_kind_forbidden")
	}
	relay := request.RouteTypeID == "ollama.subscription.local-relay" || request.RouteTypeID == "RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY"
	fileSource := request.RouteTypeID == "anthropic.subscription.messages" || request.RouteTypeID == "RT-ANTHROPIC-SUBSCRIPTION-MESSAGES" || request.RouteTypeID == "openai.subscription.app-server" || request.RouteTypeID == "RT-OPENAI-SUBSCRIPTION-APPSERVER"
	if request.ExecutionMode == "" {
		request.ExecutionMode = seam.ExecutionModeOrdinary
	}
	if !request.ExecutionMode.Valid() || !enrollmentText(request.BaseURL, 2048, true) || !enrollmentText(request.EnvironmentName, 256, !request.LocalOnly && !relay && !fileSource) {
		return request, errors.New("text_bounds")
	}
	if (request.LocalOnly || relay) && request.EnvironmentName != "" {
		return request, errors.New("local_environment_forbidden")
	}
	if !enrollmentText(request.NativeExecutable, 2048, false) {
		return request, errors.New("native_executable_bounds")
	}
	return request, nil
}

func enrollmentText(value string, limit int, required bool) bool {
	if !utf8.ValidString(value) || len(value) > limit || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return false
	}
	return !required || strings.TrimSpace(value) != ""
}

func providerEnrollmentError(err error) (seam.Code, string) {
	code := typedCode(err, seam.CodeRouteUnavailable)
	if message, ok := retiredBindingMessage(err); ok {
		return code, message
	}
	if code == seam.CodeRouteUnavailable {
		switch providerEnrollmentCause(err) {
		case "enrollment_process_unavailable", "binary_unavailable":
			return code, providerEnrollmentNativeUnavailableMessage
		case "codex_executable_mismatch":
			return code, providerEnrollmentNativeMismatchMessage
		}
	}
	if code == seam.CodeCredentialUnavailable && providerEnrollmentCause(err) == "credential_refresh_required" {
		return code, providerEnrollmentCredentialRefreshMessage
	}
	switch code {
	case seam.CodeConfigStale:
		return code, "Configuration changed before provider enrollment. Keep the exact command and request, refresh, then retry or read back."
	case seam.CodeConfigConflict, seam.CodeCommitConflict:
		return code, "Provider enrollment could not be confirmed after a configuration conflict. Keep the exact command and request for retry or readback."
	case seam.CodeProtocolUnqualified:
		return code, "Provider enrollment was refused by host validation. Keep the exact command and request; no replacement command was created."
	default:
		return code, "Provider enrollment was not confirmed. Keep the exact command and request for retry or readback; no replacement command was created."
	}
}

func providerEnrollmentCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
		return typed.UnderlyingCause.Type
	}
	return "controller_unavailable"
}
