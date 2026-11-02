package providerconfig

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
)

const (
	RouteTypeOpenAICompatHTTP = "RT-OPENAI-COMPAT-HTTP"
	VendorOpenAICompat        = "VENDOR-OPENAI-COMPAT"
)

// OperatorPrice is the account-wide rate the operator typed when the price
// source is "operator". Decimal strings in USD per million tokens.
type OperatorPrice struct {
	InputPerMillion  string `json:"input_per_million"`
	OutputPerMillion string `json:"output_per_million"`
}

// CompatSettings is the strict non-secret settings record of one
// RT-OPENAI-COMPAT-HTTP route instance. The base URL is stored exactly.
type CompatSettings struct {
	SchemaVersion int                   `json:"schema_version"`
	BaseURL       string                `json:"base_url"`
	DisplayName   string                `json:"display_name"`
	HostKind      string                `json:"host_kind"`
	PriceSource   string                `json:"price_source"`
	OperatorPrice *OperatorPrice        `json:"operator_price,omitempty"`
	Dialect       compatdialect.Dialect `json:"dialect"`
}

// DecodeCompatSettings strictly decodes and validates a route's settings.
func DecodeCompatSettings(raw json.RawMessage) (CompatSettings, error) {
	var s CompatSettings
	if err := validateSettingsBytes(raw); err != nil {
		return s, err
	}
	if err := strictDecode(raw, &s); err != nil {
		return s, fmt.Errorf("openai-compat settings: %w", err)
	}
	s.Dialect = s.Dialect.Normalize()
	if err := s.Validate(); err != nil {
		return CompatSettings{}, err
	}
	return s, nil
}

func (s CompatSettings) Validate() error {
	if s.SchemaVersion != SchemaVersion {
		return fmt.Errorf("openai-compat settings schema version %d is not supported (want %d)", s.SchemaVersion, SchemaVersion)
	}
	if err := boundedText(s.BaseURL, "base_url", 2048); err != nil {
		return err
	}
	u, err := url.Parse(s.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return fmt.Errorf("base_url must be an absolute http or https URL without userinfo, query or fragment")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !loopbackHost(u.Hostname()) {
			return fmt.Errorf("base_url: plain http is only allowed for a loopback host")
		}
	default:
		return fmt.Errorf("base_url must be an absolute http or https URL")
	}
	if strings.HasSuffix(s.BaseURL, "/") {
		return fmt.Errorf("base_url must be stored without a trailing slash")
	}
	if err := boundedDisplayText(s.DisplayName, "display_name", maxLabelBytes); err != nil {
		return err
	}
	if !compatdialect.ValidKind(s.HostKind) {
		return fmt.Errorf("host_kind %q is not registered", s.HostKind)
	}
	if !compatdialect.ValidPriceSource(s.PriceSource) {
		return fmt.Errorf("price_source %q must be listing, operator or unpriced", s.PriceSource)
	}
	if (s.PriceSource == compatdialect.PriceOperator) != (s.OperatorPrice != nil) {
		return fmt.Errorf("operator_price is required exactly when price_source is operator")
	}
	if s.OperatorPrice != nil {
		for _, v := range []string{s.OperatorPrice.InputPerMillion, s.OperatorPrice.OutputPerMillion} {
			if !decimalString(v) {
				return fmt.Errorf("operator_price values must be non-negative decimal strings")
			}
		}
	}
	return s.Dialect.Validate()
}

func loopbackHost(h string) bool {
	return strings.EqualFold(h, "localhost") || h == "127.0.0.1" || h == "::1"
}

func decimalString(v string) bool {
	if v == "" || len(v) > 24 {
		return false
	}
	dot := false
	for i, r := range v {
		switch {
		case r >= '0' && r <= '9':
		case r == '.' && !dot && i > 0 && i < len(v)-1:
			dot = true
		default:
			return false
		}
	}
	return true
}

func validateCompatSettings(raw json.RawMessage) error {
	_, err := DecodeCompatSettings(raw)
	return err
}
