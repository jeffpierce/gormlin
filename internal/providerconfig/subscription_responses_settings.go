package providerconfig

import (
	"encoding/json"
	"fmt"
)

// Subscription Responses uses the HTTP settings shape with a fixed origin.
func validateSubscriptionResponsesSettings(raw json.RawMessage) error {
	if err := validateSettingsBytes(raw); err != nil {
		return err
	}
	var settings httpSettings
	if err := strictDecode(raw, &settings); err != nil {
		return fmt.Errorf("subscription Responses settings: %w", err)
	}
	if settings.SchemaVersion != SchemaVersion {
		return fmt.Errorf("subscription Responses settings schema version %d is not supported (want %d)", settings.SchemaVersion, SchemaVersion)
	}
	if settings.BaseURL != "https://api.openai.com" {
		return fmt.Errorf("subscription Responses base_url must be https://api.openai.com")
	}
	if settings.ProtocolContractID != "" {
		return boundedText(settings.ProtocolContractID, "protocol_contract_id", maxIDBytes)
	}
	return nil
}
