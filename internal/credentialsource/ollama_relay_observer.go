package credentialsource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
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
	if ctx == nil || ctx.Err() != nil {
		return fail("source_observation_cancelled")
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
	if ctx.Err() != nil {
		return fail("source_observation_cancelled")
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
		return "", errRelayAccountID
	}
	return reply.ID, nil
}

func relayMetadata(ctx context.Context, client *http.Client, endpoint, method, path string, body []byte, target any) error {
	if client == nil || endpoint == "" || (method != http.MethodGet && method != http.MethodPost) {
		return errRelayMetadata
	}
	requestCtx, cancel := context.WithTimeout(ctx, ollamaRelayTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, method, endpoint+path, bytes.NewReader(body))
	if err != nil {
		return errRelayMetadata
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	var resp *http.Response
	if method == http.MethodGet {
		resp, err = readhttp.Do(client, req, "ollama.relay.status")
	} else {
		resp, err = client.Do(req)
	}
	if err != nil {
		if requestCtx.Err() != nil {
			return requestCtx.Err()
		}
		return errRelayMetadata
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errRelayStatus
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, ollamaRelayMetadataLimit+1))
	if err != nil || len(raw) > ollamaRelayMetadataLimit || json.Unmarshal(raw, target) != nil {
		return errRelayMetadata
	}
	return nil
}

var (
	errRelayAccountID     = &relayObservationError{reason: "account_id_missing_or_invalid"}
	errRelayCloudDisabled = &relayObservationError{reason: "cloud_disabled"}
	errRelayMetadata      = &relayObservationError{reason: "metadata_unavailable"}
	errRelayStatus        = &relayObservationError{reason: "metadata_status_rejected"}
)

type relayObservationError struct{ reason string }

func (e *relayObservationError) Error() string { return e.reason }

func relayObservationReason(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "source_observation_cancelled"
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
