package onboardinglocal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/ollamatags"
	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) pull(op *operation) error {
	payload, _ := json.Marshal(map[string]any{"model": op.pullModel, "stream": true})
	var err error
	var endpoint *url.URL
	client := m.client
	if op.kind == "embedding_setup" {
		endpoint, _, err = setupEndpoint(op.endpoint)
		client = m.downloadClient
		if err == nil {
			endpoint = endpointPath(endpoint, "/api/pull")
		}
	} else {
		endpoint, err = endpointURL(op.endpoint, "/api/pull")
	}
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(op.ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("pull status %d", response.StatusCode)
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	terminal := false
	for scanner.Scan() {
		var event struct {
			Status    string `json:"status"`
			Digest    string `json:"digest"`
			Error     string `json:"error"`
			Total     int64  `json:"total"`
			Completed int64  `json:"completed"`
		}
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			return fmt.Errorf("invalid pull progress")
		}
		if event.Total < 0 || event.Completed < 0 || event.Total == 0 && event.Completed != 0 || event.Total > 0 && event.Completed > event.Total || len(event.Status) > 256 || len(event.Digest) > 1024 || len(event.Error) > 1024 {
			return fmt.Errorf("invalid pull progress")
		}
		if event.Digest != "" || event.Total > 0 || event.Completed > 0 {
			m.progress(op, event.Digest, event.Completed, event.Total)
		}
		if event.Error != "" {
			return fmt.Errorf("provider pull failed")
		}
		if strings.EqualFold(event.Status, "success") {
			terminal = true
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if !terminal {
		return fmt.Errorf("pull stream ended without success")
	}
	return nil
}

func (m *Manager) tagsAt(ctx context.Context, endpoint string) ([]seam.LocalModel, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	parsed, scope, err := setupEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	client := m.client
	if scope == "external" {
		client = m.downloadClient
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpointPath(parsed, "/api/tags").String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := readhttp.Do(client, request, "ollama.models")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("tags status %d", response.StatusCode)
	}
	raw, err := readInventory(response.Body)
	if err != nil {
		return nil, err
	}
	rows, err := ollamatags.Decode(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid model inventory: %w", err)
	}
	models := make([]seam.LocalModel, 0, len(rows))
	for _, item := range rows {
		models = append(models, seam.LocalModel{ID: item.ID(), Digest: item.Digest, RemoteModel: item.RemoteModel, RemoteHost: item.RemoteHost})
	}
	return models, nil
}

func (m *Manager) tags(ctx context.Context, endpoint string) ([]seam.LocalModel, error) {
	tagsURL, err := endpointURL(endpoint, "/api/tags")
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, tagsURL.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := readhttp.Do(m.client, request, "ollama.models")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("tags status %d", response.StatusCode)
	}
	raw, err := readInventory(response.Body)
	if err != nil {
		return nil, err
	}
	rows, err := ollamatags.Decode(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid model inventory: %w", err)
	}
	models := make([]seam.LocalModel, 0, len(rows))
	for _, item := range rows {
		models = append(models, seam.LocalModel{ID: item.ID(), Digest: item.Digest,
			RemoteModel: item.RemoteModel, RemoteHost: item.RemoteHost})
	}
	return models, nil
}

// readInventory reads a /api/tags body of at most 8 MiB. A body that broke
// off is a read error with its cause; only a body over the limit says so.
func readInventory(body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, 8<<20+1))
	if err != nil {
		return nil, fmt.Errorf("model inventory read failed: %w", err)
	}
	if len(raw) > 8<<20 {
		return nil, fmt.Errorf("model inventory exceeds limit")
	}
	return raw, nil
}

func invalidToken(value string, limit int) bool {
	return value == "" || len(value) > limit || strings.TrimSpace(value) != value || strings.IndexFunc(value, unicode.IsControl) >= 0 || strings.IndexFunc(value, unicode.IsSpace) >= 0
}

func endpointURL(endpoint, path string) (*url.URL, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
		return nil, fmt.Errorf("invalid endpoint")
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return nil, fmt.Errorf("endpoint is not loopback")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + path
	return parsed, nil
}

func canonicalModel(model string) string {
	if strings.LastIndex(model, ":") <= strings.LastIndex(model, "/") && !strings.Contains(model, "@") {
		return model + ":latest"
	}
	return model
}
