package billing

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func parseBucket(source seam.BillingSourceConfig, raw json.RawMessage, start, end time.Time) ([]seam.BillingRow, error) {
	var bucket struct {
		StartTime  *int64            `json:"start_time"`
		EndTime    *int64            `json:"end_time"`
		StartingAt string            `json:"starting_at"`
		EndingAt   string            `json:"ending_at"`
		Results    []json.RawMessage `json:"results"`
	}
	if json.Unmarshal(raw, &bucket) != nil || bucket.Results == nil {
		return nil, &FetchError{Code: "malformed_provider_report"}
	}
	var from, until time.Time
	if source.VendorID == "VENDOR-OPENAI" {
		if bucket.StartTime == nil || bucket.EndTime == nil {
			return nil, &FetchError{Code: "malformed_provider_report"}
		}
		from, until = time.Unix(*bucket.StartTime, 0).UTC(), time.Unix(*bucket.EndTime, 0).UTC()
	} else {
		var err error
		from, err = time.Parse(time.RFC3339, bucket.StartingAt)
		if err != nil {
			return nil, &FetchError{Code: "malformed_provider_report"}
		}
		until, err = time.Parse(time.RFC3339, bucket.EndingAt)
		if err != nil {
			return nil, &FetchError{Code: "malformed_provider_report"}
		}
	}
	if !from.Before(until) || from.Before(start) || until.After(end) {
		return nil, &FetchError{Code: "provider_scope_unqualified"}
	}
	rows := make([]seam.BillingRow, 0, len(bucket.Results))
	for _, rawResult := range bucket.Results {
		row, include, err := parseResult(source, rawResult)
		if err != nil {
			return nil, err
		}
		if include {
			row.WindowStart, row.WindowEnd = from.UTC(), until.UTC()
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func parseResult(source seam.BillingSourceConfig, raw json.RawMessage) (seam.BillingRow, bool, error) {
	row := seam.BillingRow{Dimensions: map[string]string{}}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return row, false, &FetchError{Code: "malformed_provider_report"}
	}
	var amount, currency string
	if source.VendorID == "VENDOR-OPENAI" {
		var money struct {
			Value    json.Number `json:"value"`
			Currency string      `json:"currency"`
		}
		var object string
		if json.Unmarshal(fields["object"], &object) != nil || object != "organization.costs.result" || json.Unmarshal(fields["amount"], &money) != nil {
			return row, false, &FetchError{Code: "malformed_provider_report"}
		}
		amount, currency = money.Value.String(), strings.ToUpper(money.Currency)
	} else {
		if json.Unmarshal(fields["amount"], &amount) != nil || json.Unmarshal(fields["currency"], &currency) != nil {
			return row, false, &FetchError{Code: "malformed_provider_report"}
		}
		currency = strings.ToUpper(currency)
	}
	if !seam.ValidMoneyCurrency(currency) {
		return row, false, &FetchError{Code: "malformed_provider_report"}
	}
	value, err := NormalizeAmount(amount, source.VendorID == "VENDOR-ANTHROPIC")
	if err != nil {
		return row, false, &FetchError{Code: "malformed_provider_report"}
	}
	row.Money = seam.BillingMoney{Amount: value, Currency: currency}
	for _, name := range []string{"project_id", "api_key_id", "user_id", "line_item", "api_source", "quantity", "quantity_unit", "workspace_id", "description", "model", "service_tier", "speed", "token_type", "inference_geo", "context_window", "cost_type"} {
		v, present := fields[name]
		if !present {
			continue
		}
		if string(v) == "null" {
			// Anthropic null workspace is its documented default workspace.
			row.Dimensions[name] = ""
			continue
		}
		var text string
		if json.Unmarshal(v, &text) != nil {
			var number json.Number
			if name != "quantity" || json.Unmarshal(v, &number) != nil {
				return row, false, &FetchError{Code: "malformed_provider_report"}
			}
			text = number.String()
		}
		row.Dimensions[name] = text
	}
	for _, filter := range []struct {
		name   string
		values []string
	}{
		{"project_id", source.ProjectIDs}, {"api_key_id", source.APIKeyIDs}, {"workspace_id", source.WorkspaceIDs},
	} {
		if len(filter.values) == 0 {
			continue
		}
		actual, present := row.Dimensions[filter.name]
		if !present {
			return row, false, &FetchError{Code: "provider_scope_unqualified"}
		}
		matched := false
		for _, wanted := range filter.values {
			matched = matched || wanted == actual
		}
		if !matched {
			if source.VendorID != "VENDOR-ANTHROPIC" {
				return row, false, &FetchError{Code: "provider_scope_unqualified"}
			}
			return row, false, nil
		}
	}
	return row, true, nil
}
