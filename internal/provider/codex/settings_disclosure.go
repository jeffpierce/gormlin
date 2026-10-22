package codex

import (
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var unappliedSettingsOnce sync.Once

// logUnappliedSettings records that Codex never receives General's Max tokens
// or Temperature: turn/start has no fields for them. Max tokens still sizes
// Gormlin's own compaction reserve. Admin > General says the same to the user.
// Once per process at Info, then per turn at Debug, so the line is findable
// without repeating on every Codex turn.
func logUnappliedSettings(log *slog.Logger, req seam.DispatchRequest) {
	if req.Temperature == nil && req.MaxTokens <= 0 {
		return
	}
	attrs := []any{"effect", "not_sent", "reason", "codex_turn_start_has_no_field"}
	if req.Temperature != nil {
		attrs = append(attrs, "temperature", *req.Temperature)
	}
	if req.MaxTokens > 0 {
		attrs = append(attrs, "max_tokens", req.MaxTokens)
	}
	first := false
	unappliedSettingsOnce.Do(func() { first = true })
	if first {
		log.Info("codex: General max tokens and temperature are not applied on the Codex route", attrs...)
		return
	}
	log.Debug("codex: General max tokens and temperature are not applied on the Codex route", attrs...)
}
