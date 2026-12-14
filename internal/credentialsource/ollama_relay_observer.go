package credentialsource

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const OllamaLocalAccountSource = "ollama.local-account-observer.v1"

const (
	ollamaRelayMetadataLimit = 64 << 10
	ollamaRelayTimeout       = 5 * time.Second
)

// OllamaLocalAccountObserver observes the signed-in account of one explicitly
// configured local Ollama daemon. It never reads, creates, or exports a key.
type OllamaLocalAccountObserver struct{ Logger *slog.Logger }

func (*OllamaLocalAccountObserver) Kind() string { return OllamaLocalAccountSource }

func (o *OllamaLocalAccountObserver) Resolve(ctx context.Context, source credentialauthority.SourceRecord) (credentialauthority.ObservedCredential, error) {
	fail := func(reason string) (credentialauthority.ObservedCredential, error) {
		logProviderHold(oLogger(o), source, OllamaLocalAccountSource, reason)
		return credentialauthority.ObservedCredential{}, providerHTTPFailure(reason)
	}
	if reason := observationEnded(ctx); reason != "" {
		return fail(reason)
	}
	if !validProviderSource(source, OllamaLocalAccountSource) || source.Locator.Kind != "endpoint" || source.Locator.EnvName != "" {
		return fail("explicit_observer_source_required")
	}
	endpoint, ok := localEndpoint(source.Locator.Path)
	if !ok {
		return fail("endpoint_policy_unavailable")
	}
	client := ollamaRelayMetadataClient()
	id, err := observeOllamaLocalAccount(ctx, client, endpoint)
	if err != nil {
		return fail(relayObservationReason(err))
	}
	subject, err := credentialauthority.NewObservedSubject(credentialauthority.NamespaceOllamaAccount, id)
	if err != nil {
		return fail("account_subject_invalid")
	}
	if reason := observationEnded(ctx); reason != "" {
		return fail(reason)
	}
	handle := &ollamaRelayCredentialHandle{endpoint: endpoint, subject: subject, client: client}
	logProviderObserved(oLogger(o), source, OllamaLocalAccountSource)
	return credentialauthority.ObservedCredential{
		Handle: handle, EffectiveAuthClass: seam.AuthClassDelegatedAccount,
		Outcome: seam.CredentialResolved, StableIdentity: true,
		PrivateFingerprintInput: []byte(endpoint + "\x00" + id),
		MutationOwner:           credentialauthority.OwnershipVendorObserver,
		Subject:                 &subject,
	}, nil
}

type ollamaRelayAccountReply struct {
	ID string `json:"id"`
}

type ollamaRelayStatusReply struct {
	Cloud *struct {
		Disabled *bool `json:"disabled"`
	} `json:"cloud"`
}

func ollamaRelayMetadataClient() *http.Client {
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	return &http.Client{
		Transport: transport,
		Timeout:   ollamaRelayTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ProbeOllamaLocalAccount performs the relay's read-only account qualification
// for machine discovery and pre-enrollment model listing. It returns no account
// identity and creates no credential source or persisted credential.
func ProbeOllamaLocalAccount(ctx context.Context, rawEndpoint string) error {
	if ctx == nil || ctx.Err() != nil {
		return errRelayMetadata
	}
	endpoint, ok := localEndpoint(rawEndpoint)
	if !ok {
		return errRelayMetadata
	}
	client := ollamaRelayMetadataClient()
	defer client.CloseIdleConnections()
	_, err := observeOllamaLocalAccount(ctx, client, endpoint)
	return err
}

func observeOllamaLocalAccount(ctx context.Context, client *http.Client, endpoint string) (string, error) {
	if err := observeRelayCloud(ctx, client, endpoint); err != nil {
		return "", err
	}
	return observeRelayAccount(ctx, client, endpoint)
}

func observeRelayCloud(ctx context.Context, client *http.Client, endpoint string) error {
	var reply ollamaRelayStatusReply
	if err := relayMetadata(ctx, client, endpoint, http.MethodGet, "/api/status", nil, &reply); err != nil {
		return err
	}
	if reply.Cloud == nil || reply.Cloud.Disabled == nil || *reply.Cloud.Disabled {
		relayRefused(ctx, seam.Cause{Source: "credential.ollama_relay", Type: errRelayCloudDisabled.reason, Phase: seam.PhaseProvider,
			Detail: "Ollama answered HTTP 200 to GET /api/status without cloud enabled (cloud.disabled is true or missing)."})
		return errRelayCloudDisabled
	}
	return nil
}

func observeRelayAccount(ctx context.Context, client *http.Client, endpoint string) (string, error) {
	var reply ollamaRelayAccountReply
	if err := relayMetadata(ctx, client, endpoint, http.MethodPost, "/api/me", []byte("{}"), &reply); err != nil {
		return "", err
	}
	if reply.ID == "" || len(reply.ID) > 256 || !utf8.ValidString(reply.ID) || strings.IndexFunc(reply.ID, unicode.IsControl) >= 0 {
		relayRefused(ctx, seam.Cause{Source: "credential.ollama_relay", Type: errRelayAccountID.reason, Phase: seam.PhaseProvider,
			Detail: "Ollama answered HTTP 200 to POST /api/me without a usable account id."})
		return "", errRelayAccountID
	}
	return reply.ID, nil
}

var (
	errRelayAccountID     = &relayObservationError{reason: "account_id_missing_or_invalid"}
	errRelayCloudDisabled = &relayObservationError{reason: "cloud_disabled"}
	errRelayMetadata      = &relayObservationError{reason: "metadata_unavailable"}
	errRelayStatus        = &relayObservationError{reason: "metadata_status_rejected"}
)

// relayObservationError is a relay read that failed for reason. err, when
// set, is the Go error under it (relayFailed), kept in the chain so
// relayObservationReason sees a deadline or a cancellation under a body read.
type relayObservationError struct {
	reason string
	err    error
}

func (e *relayObservationError) Error() string { return e.reason }
func (e *relayObservationError) Unwrap() error { return e.err }

func relayObservationReason(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return "source_observation_cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) { // the relay read's own limit or the caller's deadline ran out
		return "deadline_exceeded"
	}
	var known *relayObservationError
	if errors.As(err, &known) {
		return known.reason
	}
	return "metadata_unavailable"
}

func (o *OllamaLocalAccountObserver) getLogger() *slog.Logger {
	if o == nil {
		return nil
	}
	return o.Logger
}

var _ credentialauthority.SourceAdapter = (*OllamaLocalAccountObserver)(nil)
