package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

// openBootTranscriptStore opens <data root>/transcripts before any window,
// recovery, or headless transcript consumer can read the opened ledger. The
// folder is always the one inside the data root: a copied or moved profile
// reads its own transcripts, whatever folder an earlier run recorded.
func openBootTranscriptStore(ctx context.Context, l *ledger.Ledger, cfg config.Config, profile bootProfile, log *slog.Logger) (*conversation.Store, error) {
	profileRoot, err := filepath.Abs(filepath.Clean(cfg.DataRoot))
	if err != nil {
		return nil, fmt.Errorf("resolve transcript profile: %w", err)
	}
	root := filepath.Join(profileRoot, "transcripts")
	store := conversation.NewStore(l, log)
	if err := store.EnableTranscriptFiles(ctx, root); err != nil {
		return nil, err
	}
	log.Info("transcript authority selected", "module", "conversation", "receipt", true,
		"authority", "plaintext-jsonl", "root", root)
	return store, nil
}
