package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FetchError deliberately excludes request URLs, response bodies and secrets.
type FetchError struct {
	Code   string
	Status int
}

func (e *FetchError) BillingFailureCode() string { return e.Code }
func (e *FetchError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("%s (HTTP %d)", e.Code, e.Status)
	}
	return e.Code
}

type billingPage struct {
	Data     []json.RawMessage `json:"data"`
	HasMore  *bool             `json:"has_more"`
	NextPage *string           `json:"next_page"`
}

// Fetch uses only the source's explicitly named environment key. It never
// substitutes a chat credential or follows redirects with an admin key.
func Fetch(ctx context.Context, source seam.BillingSourceConfig, start, end time.Time) (seam.BillingReport, error) {
	report := seam.BillingReport{Source: source, WindowStart: start, WindowEnd: end,
		Rows: []seam.BillingRow{}, PageSHA256: []string{}, Finality: "revisable"}
	key, present := os.LookupEnv(source.CredentialEnvironment)
	if !present || strings.TrimSpace(key) == "" {
		return report, &FetchError{Code: "no_billing_evidence_source"}
	}
	endpoint, query, err := providerQuery(source, start, end)
	if err != nil {
		return report, err
	}
	report.Endpoint = endpoint
	if source.VendorID == "VENDOR-ANTHROPIC" {
		report.ExcludedScope = "Anthropic Platform cost report excludes Priority Tier costs."
		if err := qualifyAnthropicOrganization(ctx, source, key, &report); err != nil {
			return report, err
		}
	}
	seen := map[string]bool{}
	for pageNumber := 0; pageNumber < 256; pageNumber++ {
		page, digest, organization, err := fetchPage(ctx, source, endpoint, query, key)
		if err != nil {
			return report, err
		}
		if organization != "" {
			if (source.OrganizationID != "" && source.OrganizationID != organization) || (report.ObservedOrganizationID != "" && report.ObservedOrganizationID != organization) {
				return report, &FetchError{Code: "provider_scope_unqualified"}
			}
			report.ObservedOrganizationID = organization
		}
		report.PageSHA256 = append(report.PageSHA256, digest)
		for _, raw := range page.Data {
			rows, err := parseBucket(source, raw, start, end)
			if err != nil {
				return report, err
			}
			report.Rows = append(report.Rows, rows...)
		}
		if !*page.HasMore {
			report.Totals, err = TotalRows(report.Rows)
			report.ObservedAt = time.Now().UTC()
			return report, err
		}
		if page.NextPage == nil || *page.NextPage == "" || seen[*page.NextPage] {
			return report, &FetchError{Code: "incomplete_provider_pagination"}
		}
		seen[*page.NextPage] = true
		query.Set("page", *page.NextPage)
	}
	return report, &FetchError{Code: "incomplete_provider_pagination"}
}

func providerQuery(source seam.BillingSourceConfig, start, end time.Time) (string, url.Values, error) {
	q := url.Values{"bucket_width": {"1d"}}
	if !start.Before(end) || !start.Equal(start.UTC().Truncate(24*time.Hour)) || !end.Equal(end.UTC().Truncate(24*time.Hour)) {
		return "", nil, &FetchError{Code: "unsupported_billing_scope"}
	}
	switch source.VendorID {
	case "VENDOR-OPENAI":
		if len(source.WorkspaceIDs) != 0 {
			return "", nil, &FetchError{Code: "unsupported_billing_scope"}
		}
		q.Set("start_time", fmt.Sprint(start.Unix()))
		q.Set("end_time", fmt.Sprint(end.Unix()))
		q.Set("limit", "180")
		q["group_by"] = []string{"project_id", "api_key_id", "line_item", "api_source"}
		q["project_ids"], q["api_key_ids"] = source.ProjectIDs, source.APIKeyIDs
		return "https://api.openai.com/v1/organization/costs", q, nil
	case "VENDOR-ANTHROPIC":
		if len(source.ProjectIDs) != 0 || len(source.APIKeyIDs) != 0 {
			return "", nil, &FetchError{Code: "unsupported_billing_scope"}
		}
		q.Set("starting_at", start.UTC().Format(time.RFC3339))
		q.Set("ending_at", end.UTC().Format(time.RFC3339))
		q.Set("limit", "31")
		q["group_by[]"] = []string{"workspace_id", "description"}
		return "https://api.anthropic.com/v1/organizations/cost_report", q, nil
	default:
		return "", nil, &FetchError{Code: "unsupported_billing_vendor"}
	}
}
