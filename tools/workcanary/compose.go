package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	_ "github.com/jeffpierce/gormlin/internal/browser/ownership"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/hostprocess"
	_ "github.com/jeffpierce/gormlin/internal/joboutput"
	_ "github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	provanthropic "github.com/jeffpierce/gormlin/internal/provider/anthropic"
	_ "github.com/jeffpierce/gormlin/internal/providergeneration"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	_ "github.com/jeffpierce/gormlin/internal/usage"
)

func init() {
	ledger.Register(conversation.ChildAdmissionMigration())
	ledger.Register(conversation.WakeAdmissionMigration())
	ledger.Register(conversation.WorkFrameMigration())
	ledger.Register(conversation.WorkDispatchMigration())
	ledger.Register(conversation.WorkAdmissionDecisionMigration())
	ledger.Register(conversation.ChildResultMigration())
	ledger.Register(conversation.ChildResultCaptureRefusalMigration())
	ledger.Register(conversation.WorkExecutionMigration())
	ledger.Register(conversation.ChildStopMigration())
}

type profile struct {
	ctx       context.Context
	log       *slog.Logger
	homeWait  *homeWaitCapture
	root      string
	ledger    *ledger.Ledger
	authority *config.Authority
	store     *conversation.Store
	endpoint  seam.SurfaceEndpoint
	resources *providerhost.Resources
	snapshot  config.Snapshot
}

func openProfile(ctx context.Context, f flags, create bool) (*profile, error) {
	if create {
		if _, err := os.Stat(f.root); err == nil {
			return nil, errors.New("create refuses a preexisting root")
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		if err := os.MkdirAll(f.root, 0o755); err != nil {
			return nil, err
		}
		if err := writeJSON(filepath.Join(f.root, markerName), marker{Kind: markerKind, Schema: stateSchema}); err != nil {
			return nil, err
		}
	} else {
		var m marker
		if err := readJSON(filepath.Join(f.root, markerName), &m); err != nil {
			return nil, fmt.Errorf("read workcanary marker: %w", err)
		}
		if m.Kind != markerKind || m.Schema != stateSchema {
			return nil, errors.New("reopen refuses an unmarked root")
		}
	}
	homeWait := newHomeWaitCapture()
	log := slog.New(newHomeWaitTee(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}), homeWait))
	seed, _, err := config.Seed(config.Flags{DataRoot: f.root}, log)
	if err != nil {
		return nil, err
	}
	if create {
		seed.CodexHome, seed.Tools.WorkspaceRoot = f.codexHome, f.root
	}
	if err := seed.Validate(); err != nil {
		return nil, fmt.Errorf("validate seed: %w", err)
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
		return nil, fmt.Errorf("migrate ledger: %w", err)
	}
	a, err := config.OpenAuthority(ctx, l, seed, log)
	if err != nil {
		return nil, err
	}
	s := conversation.NewStore(l, log)
	s.SetConfigRevisionCheck(config.CheckRevisionTx)
	s.SetWorkBindingValidator(a.ValidateWorkBinding)
	s.SetWorkDispatchValidator(a.ValidateWorkDispatch)
	s.SetHostProcessObserver(hostprocess.Observe)
	e, err := s.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		a.Close()
		return nil, err
	}
	id, err := hostprocess.Current(ctx)
	if err != nil {
		_ = s.CloseEndpoint(ctx, e)
		a.Close()
		return nil, err
	}
	if err = s.RegisterEndpointProcess(ctx, e, id); err != nil {
		_ = s.CloseEndpoint(ctx, e)
		a.Close()
		return nil, err
	}
	p := &profile{ctx: ctx, log: log, homeWait: homeWait, root: f.root, ledger: l, authority: a, store: s, endpoint: e}
	closeLedger = false
	if create {
		providersRoot := filepath.Join(f.root, "providers")
		if err := os.MkdirAll(providersRoot, 0o700); err != nil {
			_ = p.close()
			return nil, err
		}
		if err := os.Chmod(providersRoot, 0o700); err != nil {
			_ = p.close()
			return nil, err
		}
		key := credentialauthority.UnprotectedFingerprintProvider{}
		base, err := explicitBaseEnv()
		if err != nil {
			_ = p.close()
			return nil, err
		}
		resources, err := providerhost.Open(ctx, providerhost.Options{Ledger: l, Config: a, FingerprintKey: key, RequestCodec: anthropicRequestCodec{}, StreamCodec: provanthropic.NewSSECodec(log), CodexExecutable: f.executable, ManagedHomeRoot: filepath.Join(providersRoot, "native-homes"), BaseEnv: base, Logger: log})
		if err != nil {
			_ = p.close()
			return nil, err
		}
		p.resources = resources
		p.snapshot, err = providerhost.Bootstrap(ctx, resources, a, providerhost.BootstrapOptions{CodexExecutable: f.executable})
		if err != nil {
			_ = p.close()
			return nil, err
		}
	} else {
		p.snapshot, err = a.Read(ctx)
		if err != nil {
			_ = p.close()
			return nil, err
		}
	}
	return p, nil
}

func explicitBaseEnv() ([]string, error) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		return nil, errors.New("SystemRoot is required for native process environment")
	}
	return []string{"SYSTEMROOT=" + root, "WINDIR=" + root, "PATH=" + filepath.Join(root, "System32")}, nil
}

func (p *profile) close() error {
	if p == nil {
		return nil
	}
	var first error
	if p.resources != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), providerhost.ShutdownTimeout)
		if err := p.resources.Close(closeCtx); err != nil {
			first = err
		}
		cancel()
	}
	if p.endpoint.EndpointID != "" {
		if err := p.store.CloseEndpoint(p.ctx, p.endpoint); err != nil && first == nil {
			first = err
		}
	}
	if p.authority != nil {
		p.authority.Close()
	}
	if p.ledger != nil {
		if err := p.ledger.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}
