package main

import (
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
)

// openBootTranscriptStore opens <data root>/transcripts before any window,
// recovery, or headless transcript consumer can read the opened homes. The
// folder is always the one inside the data root: a copied or moved profile
// reads its own transcripts, whatever folder an earlier run recorded. It does
// not read jobs; child assignments load separately (loadBootChildOrigins).
func openBootTranscriptStore(l *homes.Homes, cfg config.Config, profile bootProfile, log *slog.Logger) (*conversation.Store, error) {
	profileRoot, err := filepath.Abs(filepath.Clean(cfg.DataRoot))
	if err != nil {
		return nil, fmt.Errorf("resolve transcript profile: %w", err)
	}
	root := filepath.Join(profileRoot, "transcripts")
	store := conversation.NewStore(l, log)
	if err := store.EnableTranscriptFiles(root); err != nil {
		return nil, err
	}
	log.Info("transcript authority selected", "module", "conversation", "receipt", true,
		"authority", "plaintext-jsonl", "root", root)
	return store, nil
}

// loadBootChildOrigins makes the children of earlier runs known before any
// window or recovery consumer runs: by id and origin, read from the head of each
// child's file (conversation/child_light.go). It needs the jobs active set, not
// the jobs index, and does not read the children's results: those load with the
// full child load that starts after the first window is published
// (boot_background.go), and every reader of them waits for it. It runs after the
// interrupted-work settle (boot_parallel.go), not inside the store open.
func loadBootChildOrigins(store *conversation.Store) error {
	return store.LoadChildAdmissions()
}
