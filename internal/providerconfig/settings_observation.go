package providerconfig

import (
	"encoding/json"
	"net/url"
)

// routeSettingsValidationRule returns a bounded rule name, never a setting
// value. It is diagnostic detail for an already-failed strict validation.
func routeSettingsValidationRule(raw json.RawMessage, descriptor RouteTypeDescriptor) string {
	if descriptor.Settings != SettingsHTTP {
		return "settings_schema_invalid"
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return "settings_json_invalid"
	}
	var version int
	if err := json.Unmarshal(value["schema_version"], &version); err != nil {
		return "schema_version_invalid"
	}
	want := descriptor.SettingsVersion
	if want == 0 {
		want = SchemaVersion
	}
	if version != want {
		return "schema_version_unsupported"
	}
	var baseURL string
	if err := json.Unmarshal(value["base_url"], &baseURL); err != nil || baseURL == "" {
		return "base_url_required"
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme == "" || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "base_url_absolute_http_required"
	}
	if u.User != nil {
		return "base_url_userinfo_forbidden"
	}
	if u.RawQuery != "" {
		return "base_url_query_forbidden"
	}
	if u.Fragment != "" {
		return "base_url_fragment_forbidden"
	}
	return "http_settings_invalid"
}
