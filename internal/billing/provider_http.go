package billing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var billingHTTP = &http.Client{Timeout: 25 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func fetchPage(ctx context.Context, source seam.BillingSourceConfig, endpoint string, query url.Values, key string) (billingPage, string, string, error) {
	var page billingPage
	body, organization, err := readBillingBody(ctx, source, endpoint+"?"+query.Encode(), key)
	if err != nil {
		return page, "", "", err
	}
	if json.Unmarshal(body, &page) != nil || page.Data == nil || page.HasMore == nil {
		return page, "", "", &FetchError{Code: "malformed_provider_report"}
	}
	return page, bodyDigest(body), organization, nil
}

func qualifyAnthropicOrganization(ctx context.Context, source seam.BillingSourceConfig, key string, report *seam.BillingReport) error {
	body, _, err := readBillingBody(ctx, source, "https://api.anthropic.com/v1/organizations/me", key)
	if err != nil {
		return err
	}
	var organization struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if json.Unmarshal(body, &organization) != nil || organization.ID == "" || organization.Type != "organization" {
		return &FetchError{Code: "malformed_provider_report"}
	}
	if source.OrganizationID != "" && source.OrganizationID != organization.ID {
		return &FetchError{Code: "provider_scope_unqualified"}
	}
	report.ObservedOrganizationID, report.OrganizationSHA256 = organization.ID, bodyDigest(body)
	return nil
}

func bodyDigest(body []byte) string {
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

func readBillingBody(ctx context.Context, source seam.BillingSourceConfig, endpoint, key string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", &FetchError{Code: "provider_transport_unavailable"}
	}
	req.Header.Set("Accept", "application/json")
	if source.VendorID == "VENDOR-OPENAI" {
		req.Header.Set("Authorization", "Bearer "+key)
		if source.OrganizationID != "" {
			req.Header.Set("OpenAI-Organization", source.OrganizationID)
		}
	} else {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	response, err := billingHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", &FetchError{Code: "provider_transport_unavailable"}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		code := "provider_http_error"
		if response.StatusCode == 401 || response.StatusCode == 403 {
			code = "provider_auth_rejected"
		}
		if response.StatusCode == 429 {
			code = "provider_rate_limited"
		}
		return nil, "", &FetchError{Code: code, Status: response.StatusCode}
	}
	const maxPage = 8 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxPage+1))
	if err != nil {
		return nil, "", &FetchError{Code: "provider_transport_unavailable"}
	}
	if len(body) > maxPage {
		return nil, "", &FetchError{Code: "provider_response_too_large"}
	}
	organization := response.Header.Get("openai-organization")
	if len(organization) > 256 || strings.ContainsAny(organization, "\r\n\x00") {
		return nil, "", &FetchError{Code: "provider_scope_unqualified"}
	}
	return body, organization, nil
}
