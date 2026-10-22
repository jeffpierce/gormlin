package onboardingkey

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

type authInspectTransport struct {
	base       http.RoundTripper
	invalidKey bool
}

func (t *authInspectTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(request)
	if err != nil || response.StatusCode != http.StatusBadRequest {
		return response, err
	}
	// Keep the original status/body for the primary Gemini parser. Only the closed
	// auth reason escapes this private bounded inspection; no message/body logging.
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, 8193))
	response.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(raw), response.Body), response.Body}
	if readErr != nil || len(raw) > 8192 {
		return response, nil
	}
	var body struct {
		Error struct {
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &body) == nil {
		for _, detail := range body.Error.Details {
			if detail.Reason == "API_KEY_INVALID" {
				t.invalidKey = true
			}
		}
	}
	return response, nil
}
func geminiAuthClient(client *http.Client) (*http.Client, *authInspectTransport) {
	copy := *client
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	inspect := &authInspectTransport{base: base}
	copy.Transport = inspect
	return &copy, inspect
}
