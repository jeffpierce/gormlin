package config

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
	if candidate == nil || candidate.authority != a || candidate.expected != cmd.ExpectedRevision ||
		prior.Revision != cmd.ExpectedRevision || candidate.next.Revision != cmd.ExpectedRevision+1 {
		return nil, configError(seam.CodeConfigStale, "provider_command_revision_changed", "Provider settings changed before command preparation.")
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
