package providerconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"unicode"
	"unicode/utf8"
)

const (
	maxSettingsBytes = 64 * 1024
	maxIDBytes       = 256
	maxLabelBytes    = 256
	maxPurposeBytes  = 512
	maxModelBytes    = 256
)

type httpSettings struct {
	SchemaVersion      int    `json:"schema_version"`
	BaseURL            string `json:"base_url"`
	ProtocolContractID string `json:"protocol_contract_id,omitempty"`
}

type processSettings = ProcessSettings

func validateHTTPSettings(raw json.RawMessage, expectedVersion int) error {
	if err := validateSettingsBytes(raw); err != nil {
		return err
	}
	var settings httpSettings
	if err := strictDecode(raw, &settings); err != nil {
		return fmt.Errorf("http settings: %w", err)
	}
	if settings.SchemaVersion != expectedVersion {
		return fmt.Errorf("http settings schema version %d is not supported (want %d)", settings.SchemaVersion, expectedVersion)
	}
	if err := boundedText(settings.BaseURL, "base_url", 2048); err != nil {
		return err
	}
	u, err := url.Parse(settings.BaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("base_url must be an absolute http or https URL")
	}
	if u.User != nil {
		return fmt.Errorf("base_url must not contain userinfo")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("base_url must not contain query or fragment credential configuration")
	}
	if settings.ProtocolContractID != "" {
		if err := boundedText(settings.ProtocolContractID, "protocol_contract_id", maxIDBytes); err != nil {
			return err
		}
	}
	return nil
}

func validateProcessSettings(raw json.RawMessage, expectedVersion int) error {
	if err := validateSettingsBytes(raw); err != nil {
		return err
	}
	var settings processSettings
	if err := strictDecode(raw, &settings); err != nil {
		return fmt.Errorf("process settings: %w", err)
	}
	if settings.SchemaVersion != expectedVersion {
		return fmt.Errorf("process settings schema version %d is not supported (want %d)", settings.SchemaVersion, expectedVersion)
	}
	if _, err := settings.SelectedInstallation(); err != nil {
		return err
	}
	if settings.ProtocolContractID != "" {
		if err := boundedText(settings.ProtocolContractID, "protocol_contract_id", maxIDBytes); err != nil {
			return err
		}
	}
	return nil
}

func strictDecode(raw []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err == nil {
		return fmt.Errorf("multiple JSON values")
	} else if err != io.EOF {
		return fmt.Errorf("trailing JSON: %w", err)
	}
	return nil
}

func validateSettingsBytes(raw []byte) error {
	if len(raw) == 0 {
		return fmt.Errorf("settings are required")
	}
	if len(raw) > maxSettingsBytes {
		return fmt.Errorf("settings exceed %d bytes", maxSettingsBytes)
	}
	if !json.Valid(raw) {
		return fmt.Errorf("settings are not valid JSON")
	}
	return nil
}

func boundedID(value, field string) error { return boundedText(value, field, maxIDBytes) }

func boundedText(value, field string, maxBytes int) error {
	if value == "" {
		return fmt.Errorf("%s is required", field)
	}
	if len(value) > maxBytes {
		return fmt.Errorf("%s exceeds %d bytes", field, maxBytes)
	}
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s is not valid UTF-8", field)
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("%s contains whitespace or control characters", field)
		}
	}
	return nil
}

func boundedDisplayText(value, field string, maxBytes int) error {
	if value == "" {
		return fmt.Errorf("%s is required", field)
	}
	if len(value) > maxBytes {
		return fmt.Errorf("%s exceeds %d bytes", field, maxBytes)
	}
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s is not valid UTF-8", field)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("%s contains control characters", field)
		}
	}
	return nil
}

func validBillingClass(value string) bool {
	return value == BillingSubscription || value == BillingMeteredAPI || value == BillingLocal
}
