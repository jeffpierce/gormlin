package ms365mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
)

// Settings are the app registration's ids: identifiers, not secrets.
type Settings struct {
	ClientID string `json:"client_id"`
	TenantID string `json:"tenant_id"`
}

var (
	guidPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	tenantPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,127}$`)
)

// Validate checks both ids; an empty tenant means "organizations".
func (s Settings) Validate() (Settings, error) {
	if !guidPattern.MatchString(s.ClientID) {
		return s, errors.New("client_id_invalid: the application (client) ID is a GUID like 00000000-0000-0000-0000-000000000000")
	}
	if s.TenantID == "" {
		s.TenantID = "organizations"
	}
	if !tenantPattern.MatchString(s.TenantID) {
		return s, fmt.Errorf("tenant_id_invalid: use the directory (tenant) ID GUID, a verified domain, or organizations")
	}
	return s, nil
}

func (l Layout) readSettings() (Settings, error) {
	raw, err := os.ReadFile(l.Settings)
	if errors.Is(err, os.ErrNotExist) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		return Settings{}, fmt.Errorf("settings_unreadable: %w", err)
	}
	return s, nil
}

func (l Layout) writeSettings(s Settings) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := l.Settings + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, l.Settings)
}
