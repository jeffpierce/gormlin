package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// PrepareProviderCommand pairs a provider command with the candidate built from
// it. It does not compare revisions: the activation coordinator re-applies the
// command's delta to the live settings before it gets here, and publication
// makes the one exact check under the write lock.
func (a *Authority) PrepareProviderCommand(_ context.Context, cmd ProviderCommand, candidate *PreparedProviderChange) (*PreparedProviderCommand, error) {
	cmd = cloneProviderCommand(cmd)
	if err := validateProviderCommand(cmd); err != nil {
		return nil, err
	}
	if a == nil || a.homes == nil {
		return nil, configError(seam.CodePolicyUnavailable, "homes_missing", "Durable configuration is unavailable.")
	}
	prior, err := a.activeSnapshot()
	if err != nil {
		return nil, err
	}
	if candidate == nil || candidate.authority != a {
		return nil, configError(seam.CodeConfigInvalid, "provider_command_candidate_missing", "The provider command candidate is missing.")
	}
	return &PreparedProviderCommand{authority: a, command: cmd, candidate: candidate, prior: prior}, nil
}

func validateProviderCommand(cmd ProviderCommand) error {
	if !boundedCommandID(cmd.CommandID) {
		return configError(seam.CodeConfigInvalid, "provider_command_id", "The provider command ID is missing or too long.")
	}
	if cmd.ExpectedRevision == 0 {
		return configError(seam.CodeConfigInvalid, "provider_command_revision", "The provider command revision is invalid.")
	}
	if !boundedCommandText(cmd.Source, maxProviderCommandTextBytes) {
		return configError(seam.CodeConfigInvalid, "provider_command_source", "The provider command source is missing or too long.")
	}
	desiredRaw, err := json.Marshal(cmd.Desired)
	if err != nil || len(desiredRaw) > maxProviderCommandJSONBytes {
		return configError(seam.CodeConfigInvalid, "provider_desired_size", "The provider desired state exceeds the bounded command size.")
	}
	report := cmd.Desired.ValidateStructure(providerconfig.DefaultRegistry())
	if !report.Valid() {
		return configError(seam.CodeConfigInvalid, "provider_desired_invalid", "The provider desired state is structurally invalid.")
	}
	if cmd.RequestLimits != nil {
		raw, err := json.Marshal(*cmd.RequestLimits)
		if err != nil || len(raw) > maxProviderCommandJSONBytes {
			return configError(seam.CodeConfigInvalid, "provider_request_limits_size", "The provider request limits exceed the bounded command size.")
		}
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

func providerReceiptNow() time.Time { return time.Now().UTC() }

// ProviderBaseMovedCause is the publication's typed cause when the live
// settings revision is no longer the one the candidate was built on. It is an
// instruction to the activation coordinator to re-apply the delta, not a
// refusal shown to anyone.
const ProviderBaseMovedCause = "provider_base_moved"

// IsProviderBaseMoved reports whether err carries ProviderBaseMovedCause.
func IsProviderBaseMoved(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Type == ProviderBaseMovedCause
}
