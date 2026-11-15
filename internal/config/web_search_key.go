package config

import (
	"fmt"
	"log/slog"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/secretstore"
)

// The Brave web_search key is a credential. In memory it is plaintext (the
// web_search tool reads it per call); on disk it is the secretstore protected
// form, like an MCP server's environment values (mcp_secrets.go). The Admin
// view carries only whether one is set, never the value.

const (
	webSearchKeyID      = "web-search/brave"
	webSearchKeySubject = "web search (Brave) API key"
	webSearchKeyMax     = 512
)

// validateWebSearchKey states why a typed key is refused, before it is stored.
// An empty key is how the operator clears it.
func validateWebSearchKey(key string) error {
	if len(key) > webSearchKeyMax {
		return &FieldError{Field: "WebSearchBraveKey", Reason: fmt.Sprintf("must be at most %d characters", webSearchKeyMax)}
	}
	if strings.IndexFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return &FieldError{Field: "WebSearchBraveKey", Reason: "must not contain spaces or control characters"}
	}
	return nil
}

// sealWebSearchKey protects the key in the storage copy. A key the store cannot
// protect stays plaintext and raises the Admin notice; saving never fails for
// it. Clearing the key removes its settings reference only after publication.
func sealWebSearchKey(stored *Config) {
	finish := stageConfigSecrets(stored)
	finish(true)
}

// openWebSearchKey replaces a protected stored key with its plaintext. upgrade
// reports a plaintext stored key, which the caller persists once to protect. A
// protected key that cannot be opened stays in protected form with its cause
// logged, so web_search refuses (it is not a usable key) instead of sending a
// wrong one.
func openWebSearchKey(cfg *Config) (upgrade bool) {
	value := cfg.WebSearchBraveKey
	plain, protected, err := secretstore.Unprotect(value)
	if err != nil {
		slog.Default().Error("web search key could not be opened", "module", "config", "store", secretstore.Method(), "receipt", true, "cause", err.Error())
		return false
	}
	if !protected {
		return value != ""
	}
	cfg.WebSearchBraveKey = string(plain)
	return false
}
