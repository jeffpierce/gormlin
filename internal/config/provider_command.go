package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type providerCommandDigestInput struct {
	CommandID            seam.OpaqueID            `json:"command_id"`
	ExpectedRevision     uint64                   `json:"expected_revision"`
	Source               string                   `json:"source"`
	Endpoint             *seam.SurfaceEndpoint    `json:"endpoint"`
	Desired              providerconfig.Desired   `json:"desired"`
	RequestLimits        *[]seam.RequestLimitRule `json:"request_limits,omitempty"`
	CredentialPlanDigest string                   `json:"credential_plan_digest"`
}

// LookupProviderCommand validates the command and reports that no earlier
// receipt exists: provider command receipts are not retained, so a command is
// never recognized as a replay.
func (a *Authority) LookupProviderCommand(_ context.Context, cmd ProviderCommand) (ProviderCommandReceipt, bool, error) {
	cmd = cloneProviderCommand(cmd)
	if _, err := validateProviderCommand(cmd); err != nil {
		return ProviderCommandReceipt{}, false, err
	}
	if a == nil || a.ledger == nil {
		return ProviderCommandReceipt{}, false, configError(seam.CodePolicyUnavailable, "homes_missing", "Durable configuration is unavailable.")
	}
	return ProviderCommandReceipt{}, false, nil
}

func (a *Authority) PrepareProviderCommand(ctx context.Context, cmd ProviderCommand, candidate *PreparedProviderChange) (*PreparedProviderCommand, error) {
	cmd = cloneProviderCommand(cmd)
	digest, err := validateProviderCommand(cmd)
	if err != nil {
		return nil, err
	}
	if a == nil || a.ledger == nil {
		return nil, configError(seam.CodePolicyUnavailable, "homes_missing", "Durable configuration is unavailable.")
	}
	if candidate == nil || candidate.authority != a {
		return nil, configError(seam.CodeConfigInvalid, "provider_candidate_owner", "The provider candidate belongs to a different configuration authority.")
	}
	if candidate.expected != cmd.ExpectedRevision {
		return nil, configError(seam.CodeConfigStale, "provider_candidate_revision", "The provider candidate uses a different configuration revision.")
	}
	if err := a.commandMatchesCandidate(ctx, cmd, candidate); err != nil {
		return nil, err
	}
	return &PreparedProviderCommand{authority: a, command: cmd, digest: digest, candidate: candidate}, nil
}

func (a *Authority) commandMatchesCandidate(ctx context.Context, cmd ProviderCommand, candidate *PreparedProviderChange) error {
	next := candidate.Snapshot()
	if next.Revision != cmd.ExpectedRevision+1 || next.Config.Providers == nil {
		return configError(seam.CodeConfigInvalid, "provider_candidate_shape", "The provider candidate does not carry the expected normalized state.")
	}
	desiredRaw, err := json.Marshal(cmd.Desired)
	if err != nil {
		return configError(seam.CodeConfigInvalid, "provider_desired_digest", "The provider desired state could not be digested.")
	}
	candidateRaw, err := json.Marshal(next.Config.Providers.Desired)
	if err != nil || !bytes.Equal(desiredRaw, candidateRaw) {
		return configError(seam.CodeConfigConflict, "provider_desired_changed", "The provider desired state differs from the prepared candidate.")
	}
	current, err := a.revisionSnapshot(cmd.ExpectedRevision)
	if err != nil {
		return err
	}
	if cmd.RequestLimits == nil {
		if !sameJSON(current.Config.RequestLimits, next.Config.RequestLimits) {
			return configError(seam.CodeConfigConflict, "provider_request_limits_changed", "The prepared provider candidate changed request limits without an explicit replacement.")
		}
	} else if !sameRequestLimits(*cmd.RequestLimits, next.Config.RequestLimits) {
		return configError(seam.CodeConfigConflict, "provider_request_limits_changed", "The prepared provider candidate does not match the complete request-limit replacement.")
	}
	return nil
}

// Request-limit normalization represents an empty complete replacement as nil.
// Treat nil and [] as the same empty policy while retaining exact comparison
// for every populated replacement.
func sameRequestLimits(left, right []seam.RequestLimitRule) bool {
	if len(left) == 0 && len(right) == 0 {
		return true
	}
	return sameJSON(left, right)
}

func validateProviderCommand(cmd ProviderCommand) (string, error) {
	if !boundedCommandID(cmd.CommandID) {
		return "", configError(seam.CodeConfigInvalid, "provider_command_id", "The provider command ID is missing or too long.")
	}
	if cmd.ExpectedRevision == 0 || cmd.ExpectedRevision > math.MaxInt64 {
		return "", configError(seam.CodeConfigInvalid, "provider_command_revision", "The provider command revision is invalid.")
	}
	if !boundedCommandText(cmd.Source, maxProviderCommandTextBytes) {
		return "", configError(seam.CodeConfigInvalid, "provider_command_source", "The provider command source is missing or too long.")
	}
	// CLI startup and the host-owned watched-file path have no GUI endpoint.
	// Every other source, and any endpoint supplied by either source, retains
	// the complete surface identity checks. Source and endpoint remain in the
	// canonical digest, so file:<digest> replay/readback stays exact.
	if cmd.Endpoint != nil || (cmd.Source != "cli" && cmd.Source != "file") {
		if err := validateEndpoint(cmd.Endpoint); err != nil {
			return "", err
		}
	}
	if len(cmd.CredentialPlanDigest) != sha256.Size*2 {
		return "", configError(seam.CodeConfigInvalid, "provider_credential_plan_digest", "The provider credential plan digest is invalid.")
	}
	if _, err := hex.DecodeString(cmd.CredentialPlanDigest); err != nil || strings.ToLower(cmd.CredentialPlanDigest) != cmd.CredentialPlanDigest {
		return "", configError(seam.CodeConfigInvalid, "provider_credential_plan_digest", "The provider credential plan digest is invalid.")
	}
	desiredRaw, err := json.Marshal(cmd.Desired)
	if err != nil || len(desiredRaw) > maxProviderCommandJSONBytes {
		return "", configError(seam.CodeConfigInvalid, "provider_desired_size", "The provider desired state exceeds the bounded command size.")
	}
	report := cmd.Desired.ValidateStructure(providerconfig.DefaultRegistry())
	if !report.Valid() {
		return "", configError(seam.CodeConfigInvalid, "provider_desired_invalid", "The provider desired state is structurally invalid.")
	}
	if cmd.RequestLimits != nil {
		raw, err := json.Marshal(*cmd.RequestLimits)
		if err != nil || len(raw) > maxProviderCommandJSONBytes {
			return "", configError(seam.CodeConfigInvalid, "provider_request_limits_size", "The provider request limits exceed the bounded command size.")
		}
	}
	input := providerCommandDigestInput{CommandID: cmd.CommandID, ExpectedRevision: cmd.ExpectedRevision, Source: cmd.Source, Endpoint: cmd.Endpoint, Desired: cmd.Desired, RequestLimits: cmd.RequestLimits, CredentialPlanDigest: cmd.CredentialPlanDigest}
	raw, err := json.Marshal(input)
	if err != nil || len(raw) > maxProviderCommandJSONBytes {
		return "", configError(seam.CodeConfigInvalid, "provider_command_digest", "The provider command could not be digested.")
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func validateEndpoint(endpoint *seam.SurfaceEndpoint) error {
	if endpoint == nil || !boundedCommandID(endpoint.EndpointID) || !boundedCommandID(endpoint.PrincipalID) || !boundedCommandID(endpoint.HostID) || endpoint.Generation <= 0 {
		return configError(seam.CodeConfigInvalid, "provider_command_endpoint", "The provider command endpoint is invalid.")
	}
	return nil
}
func boundedCommandID(value seam.OpaqueID) bool {
	return value != "" && len(value) <= maxProviderCommandIDBytes
}
func boundedCommandText(value string, max int) bool {
	return value != "" && len(value) <= max
}
func sameJSON(left, right any) bool {
	l, errL := json.Marshal(left)
	r, errR := json.Marshal(right)
	return errL == nil && errR == nil && bytes.Equal(l, r)
}
func decodeProviderReceipt(raw string) (ProviderCommandReceipt, error) {
	if len(raw) == 0 {
		return ProviderCommandReceipt{}, configError(seam.CodePolicyUnavailable, "provider_receipt_size", "The saved provider command receipt is unreadable.")
	}
	var receipt ProviderCommandReceipt
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		return ProviderCommandReceipt{}, configError(seam.CodePolicyUnavailable, "provider_receipt_json", "The saved provider command receipt is unreadable.")
	}
	if receipt.Outcome != "applied" || receipt.CommandID == "" || receipt.ReceiptID == "" || receipt.ResultingRevision == 0 {
		return ProviderCommandReceipt{}, configError(seam.CodePolicyUnavailable, "provider_receipt_shape", "The saved provider command receipt is invalid.")
	}
	return receipt, nil
}

func providerReceiptNow() time.Time { return time.Now().UTC() }
