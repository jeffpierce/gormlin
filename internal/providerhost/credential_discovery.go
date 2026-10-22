package providerhost

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Credential discovery implements contracts/catalog/credential-discovery.v1.md:
// the app discovers machine facts itself so no surface asks the operator for
// one. Rows expose only bounded source or host facts. No credential value,
// length, prefix, or fingerprint reaches a row, a log line, or a diagnostic,
// and nothing here enrolls a source, refreshes a vendor profile, or changes a
// selection.

const (
	credentialDiscoveryProbeTimeout = 3 * time.Second
	credentialDiscoveryDeadline     = 10 * time.Second
)

// credentialDiscoveryProviderOrder fixes the row order of the env candidate
// table so a repeated read returns the same rows in the same order.
var credentialDiscoveryProviderOrder = []seam.CredentialSourceProvider{
	seam.CredentialSourceProviderAnthropic,
	seam.CredentialSourceProviderOpenAI,
	seam.CredentialSourceProviderGemini,
	seam.CredentialSourceProviderOllama,
}

// CredentialDiscoverer is the host side of gormlin.credential-discovery.v1. It
// owns the candidate table; the page names nothing.
type CredentialDiscoverer struct {
	authority *config.Authority
	resources *Resources
	owner     seam.OpaqueID
	log       *slog.Logger
	client    *http.Client
	now       func() time.Time
}

// NewCredentialDiscovery builds the machine-fact read. authority supplies the
// configured Claude sign-in path, resources the Codex executable this host has
// already prepared. Both may be nil: the affected row then reports not-checked
// with a cause rather than an assumed absent.
func NewCredentialDiscovery(authority *config.Authority, resources *Resources, owner seam.OpaqueID, log *slog.Logger) *CredentialDiscoverer {
	if log == nil {
		log = slog.Default()
	}
	return &CredentialDiscoverer{authority: authority, resources: resources, owner: owner, log: log,
		client: &http.Client{
			Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
			Timeout:       credentialDiscoveryProbeTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now: time.Now,
	}
}

// Owner is the principal this read was composed for. The bridge stamps the
// request principal; a mismatch is refused rather than served.
func (d *CredentialDiscoverer) Owner() seam.OpaqueID {
	if d == nil {
		return ""
	}
	return d.owner
}

// Discover returns one fresh bounded observation. A failed probe degrades that
// one row's state and cause; only a whole-read failure returns an error.
func (d *CredentialDiscoverer) Discover(ctx context.Context, request seam.CredentialDiscoveryRequest) (seam.CredentialDiscoverySnapshot, error) {
	if d == nil {
		return seam.CredentialDiscoverySnapshot{}, machineFactError(seam.CodeRouteUnavailable, "credential_discovery_unavailable",
			"Gormlin has no credential discovery for this host endpoint right now. Read the sources again once the host reports ready.")
	}
	if ctx == nil || ctx.Err() != nil {
		return seam.CredentialDiscoverySnapshot{}, machineFactError(seam.CodeRouteUnavailable, "credential_discovery_cancelled",
			"This credential discovery read stopped before it observed anything. Read the sources again.")
	}
	if request.PrincipalID == "" || (d.owner != "" && request.PrincipalID != d.owner) {
		return seam.CredentialDiscoverySnapshot{}, machineFactError(seam.CodeProtocolUnqualified, "credential_discovery_principal_invalid",
			"This credential discovery read arrived for a different host endpoint. Read the sources again from the current surface.")
	}
	readCtx, cancel := context.WithTimeout(ctx, credentialDiscoveryDeadline)
	defer cancel()
	operationID := string(seam.NewOpaqueID())
	started := d.now()
	rows := make([]seam.DiscoveredCredentialSource, 0, 8)
	rows = append(rows, d.envRows()...)
	rows = append(rows, d.claudeSignInRow(readCtx, operationID))
	rows = append(rows, d.ollamaLocalRow(readCtx, operationID))
	rows = append(rows, d.ollamaSignedInRow(readCtx, operationID))
	rows = append(rows, d.codexRow(readCtx, operationID))
	// The three prerequisite-executable rows the Claude subscription route needs
	// (credential_discovery_executables.go). They are machine facts, never
	// credentials, and they are last so the credential rows above keep their order.
	rows = append(rows, d.executableRows(operationID)...)
	if len(rows) > seam.CredentialDiscoverySourceLimit {
		rows = rows[:seam.CredentialDiscoverySourceLimit]
	}
	observed := d.now().UTC()
	for _, row := range rows {
		d.log.Debug("credential discovery row", "module", "providerhost", "operation_id", operationID,
			"source_id", row.SourceID, "provider", string(row.Provider), "kind", string(row.Kind),
			"state", string(row.State), "cause_type", string(row.CauseType),
			"provenance", string(row.Provenance), "endpoint", row.Endpoint)
	}
	d.log.Info("credential discovery observed", "module", "providerhost", "operation_id", operationID,
		"sources", len(rows), "duration_ms", observed.Sub(started.UTC()).Milliseconds())
	return seam.CredentialDiscoverySnapshot{SchemaVersion: seam.CredentialDiscoverySchema,
		ObservedAt: observed.Format(time.RFC3339Nano), Sources: rows}, nil
}

// envRows report presence only, from os.LookupEnv inside this host. The value is
// never read into a variable that outlives the check, never measured, and never
// logged; only the name and the found/absent fact leave this function.
func (d *CredentialDiscoverer) envRows() []seam.DiscoveredCredentialSource {
	rows := make([]seam.DiscoveredCredentialSource, 0, 6)
	for _, provider := range credentialDiscoveryProviderOrder {
		for _, name := range seam.CredentialDiscoveryEnvNames[provider] {
			state := seam.CredentialSourceAbsent
			if _, present := os.LookupEnv(name); present {
				state = seam.CredentialSourceFound
			}
			rows = append(rows, seam.DiscoveredCredentialSource{
				SourceID: "env:" + string(provider) + ":" + name, Provider: provider,
				Kind: seam.CredentialSourceKindEnv, Label: name, State: state, EnvName: name,
			})
		}
	}
	return rows
}

// claudeSignInRow classifies the configured file or Keychain store for the
// OAuth record consumed by anthropic.vendor-oauth-observer.v1. Discovery never
// returns record data and never refreshes or writes the store. The path itself
// stays out of the reply and out of the log.
func (d *CredentialDiscoverer) claudeSignInRow(ctx context.Context, operationID string) seam.DiscoveredCredentialSource {
	row := seam.DiscoveredCredentialSource{SourceID: "file:anthropic:claude-signin",
		Provider: seam.CredentialSourceProviderAnthropic, Kind: seam.CredentialSourceKindClaudeSignInFile,
		Label: "Claude Code OAuth", State: seam.CredentialSourceNotChecked,
		CauseType: seam.CredentialCauseObservationUnavailable}
	if d.authority == nil {
		return row
	}
	snapshot, err := d.authority.Read(ctx)
	if err != nil {
		d.log.Debug("credential discovery config unavailable", "module", "providerhost",
			"operation_id", operationID, "source_id", row.SourceID, "cause_type", string(row.CauseType))
		return row
	}
	path := snapshot.Config.ClaudeCredentialsPath
	if path == "" || !filepath.IsAbs(path) {
		return row
	}
	present, store, presenceErr := credentialsource.ClaudeOAuthSignInPresence(ctx, path)
	if presenceErr != nil {
		d.log.Debug("Claude OAuth source classification unavailable", "module", "providerhost",
			"operation_id", operationID, "source_id", row.SourceID,
			"read_cause", presenceErr.Error())
		return row
	}
	row.CauseType = ""
	if present {
		row.State = seam.CredentialSourceFound
	} else {
		row.State = seam.CredentialSourceAbsent
	}
	d.log.Debug("Claude OAuth source classification observed", "module", "providerhost",
		"operation_id", operationID, "source_id", row.SourceID,
		"state", string(row.State), "store", store)
	return row
}

// ollamaLocalRow probes the one fixed loopback daemon address discovery is
// allowed to touch. It reads no response body: reachability is the whole fact.
func (d *CredentialDiscoverer) ollamaLocalRow(ctx context.Context, operationID string) seam.DiscoveredCredentialSource {
	endpoint := seam.CredentialDiscoveryOllamaEndpoint
	row := seam.DiscoveredCredentialSource{SourceID: "endpoint:ollama:local",
		Provider: seam.CredentialSourceProviderOllama, Kind: seam.CredentialSourceKindOllamaLocal,
		Label: "Ollama local server", State: seam.CredentialSourceUnreachable, Endpoint: endpoint,
		CauseType: seam.CredentialCauseEndpointUnreachable}
	if d.client == nil {
		row.CauseType = seam.CredentialCauseObservationUnavailable
		row.State = seam.CredentialSourceNotChecked
		return row
	}
	probeCtx, cancel := context.WithTimeout(ctx, credentialDiscoveryProbeTimeout)
	defer cancel()
	started := d.now()
	request, err := http.NewRequestWithContext(probeCtx, http.MethodGet, endpoint+"/api/tags", nil)
	if err != nil {
		row.State, row.CauseType = seam.CredentialSourceNotChecked, seam.CredentialCauseObservationUnavailable
		return row
	}
	request.Header.Set("Accept", "application/json")
	response, err := readhttp.Do(d.client, request, "ollama.models")
	if err == nil {
		defer response.Body.Close()
		if response.StatusCode >= 200 && response.StatusCode < 300 {
			row.State, row.CauseType = seam.CredentialSourceFound, ""
		}
	}
	d.log.Debug("credential discovery endpoint probe", "module", "providerhost", "operation_id", operationID,
		"source_id", row.SourceID, "provider", string(row.Provider), "kind", string(row.Kind),
		"endpoint", endpoint, "state", string(row.State), "cause_type", string(row.CauseType),
		"duration_ms", d.now().Sub(started).Milliseconds())
	return row
}

// ollamaSignedInRow observes the authenticated daemon through the same bounded
// read-only probe as the enrollment observer. Discovery never creates a source
// or persists the observed account identity.
func (d *CredentialDiscoverer) ollamaSignedInRow(ctx context.Context, operationID string) seam.DiscoveredCredentialSource {
	endpoint := seam.CredentialDiscoveryOllamaEndpoint
	row := seam.DiscoveredCredentialSource{SourceID: "account:ollama:signed-in",
		Provider: seam.CredentialSourceProviderOllama, Kind: seam.CredentialSourceKindOllamaSignedIn,
		Label: "Ollama account", State: seam.CredentialSourceNotChecked, Endpoint: endpoint,
		CauseType: seam.CredentialCauseObservationUnavailable}
	started := d.now()
	if credentialsource.ProbeOllamaLocalAccount(ctx, endpoint) == nil {
		row.State, row.CauseType = seam.CredentialSourceFound, ""
	}
	d.log.Debug("credential discovery Ollama account probe", "module", "providerhost",
		"operation_id", operationID, "source_id", row.SourceID, "provider", string(row.Provider),
		"kind", string(row.Kind), "endpoint", endpoint, "state", string(row.State),
		"cause_type", string(row.CauseType), "duration_ms", d.now().Sub(started).Milliseconds())
	return row
}

// machineFactError is the whole-read (or whole-command) failure. It asserts
// nothing about the machine: it reports that this observation did not happen and
// that repeating it is safe, because both seams are stateless and idempotent.
func machineFactError(code seam.Code, cause, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetrySafeAfterBackoff,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "providerhost.machine-facts", Type: cause, Message: message}}
}

var _ seam.CredentialDiscovery = (*CredentialDiscoverer)(nil)
