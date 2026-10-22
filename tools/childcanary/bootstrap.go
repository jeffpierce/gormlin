package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	_ "github.com/jeffpierce/gormlin/internal/browser/ownership"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	_ "github.com/jeffpierce/gormlin/internal/credentialauthority"
	_ "github.com/jeffpierce/gormlin/internal/joboutput"
	_ "github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	_ "github.com/jeffpierce/gormlin/internal/providergeneration"
	_ "github.com/jeffpierce/gormlin/internal/usage"
)

// The blank imports register every non-provider migration needed by a clean
// operational ledger. provideractivation is deliberately absent: its runtime
// is outside this witness, so migration 18 is registered directly below.
func init() {
	ledger.Register(config.ProviderCommandMigration())
	ledger.Register(conversation.ChildAdmissionMigration())
	ledger.Register(conversation.WakeAdmissionMigration())
	ledger.Register(conversation.WorkFrameMigration())
}

type profile struct {
	ctx       context.Context
	log       *slog.Logger
	seed      config.Config
	ledger    *ledger.Ledger
	authority *config.Authority
	store     *conversation.Store
}

func openProfile(ctx context.Context, root string, create bool) (*profile, error) {
	if create {
		if _, err := os.Stat(root); err == nil {
			return nil, fmt.Errorf("create refuses preexisting root %q", root)
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("inspect canary root: %w", err)
		}
		if err := os.MkdirAll(root, 0o755); err != nil {
			return nil, fmt.Errorf("create canary root: %w", err)
		}
		if err := writeMarker(root); err != nil {
			return nil, err
		}
	} else if err := validateMarker(root); err != nil {
		return nil, err
	}

	log := logForCanary()
	seed, _, err := config.Seed(config.Flags{DataRoot: root}, log)
	if err != nil {
		return nil, fmt.Errorf("seed isolated configuration: %w", err)
	}
	seed.CodexHome = filepath.Join(root, "codex-home")
	seed.ClaudeCredentialsPath = filepath.Join(root, "claude-credentials.json")
	seed.Tools.WorkspaceRoot = root
	providers, err := canaryProviderState()
	if err != nil {
		return nil, err
	}
	seed.Providers = &providers
	seed.Bindings = nil
	if err := seed.Validate(); err != nil {
		return nil, fmt.Errorf("validate isolated configuration: %w", err)
	}

	l, err := ledger.Open(ctx, seed.LedgerPath, log)
	if err != nil {
		return nil, err
	}
	closeLedger := true
	defer func() {
		if closeLedger {
			_ = l.Close()
		}
	}()
	if _, _, err = l.Migrate(ctx); err != nil {
		return nil, fmt.Errorf("migrate isolated ledger: %w", err)
	}
	authority, err := config.OpenAuthority(ctx, l, seed, log)
	if err != nil {
		return nil, fmt.Errorf("open isolated configuration authority: %w", err)
	}
	store := conversation.NewStore(l, log)
	closeLedger = false
	return &profile{ctx: ctx, log: log, seed: seed, ledger: l, authority: authority, store: store}, nil
}

func (p *profile) close() error {
	if p == nil {
		return nil
	}
	p.authority.Close()
	return p.ledger.Close()
}

func writeMarker(root string) error {
	return writeBounded(filepath.Join(root, markerName), marker{Kind: markerKind, Schema: stateSchema})
}

func validateMarker(root string) error {
	info, err := os.Stat(root)
	if err != nil {
		return fmt.Errorf("reopen root: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("reopen root is not a directory")
	}
	var m marker
	if err := readBounded(filepath.Join(root, markerName), &m); err != nil {
		return fmt.Errorf("read canary marker: %w", err)
	}
	if m.Kind != markerKind || m.Schema != stateSchema {
		return fmt.Errorf("reopen refuses an unmarked root")
	}
	return nil
}
