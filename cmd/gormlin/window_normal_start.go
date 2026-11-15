package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/onboardinglocal"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	toolspalacememory "github.com/jeffpierce/gormlin/internal/tools/palacememory"
	toolspalacesemantic "github.com/jeffpierce/gormlin/internal/tools/palacesemantic"
)

// Palace construction is split from window composition so ownership and every
// partial-start cleanup remain visible together within the file-size limit.
func (w *windowStartup) openNormalPalace(ctx context.Context, d windowDeps, normal *windowNormal) (*palacestore.Store, error) {
	if normal.palace == nil {
		palace, _, err := openOwnedPalace(ctx, d.cfg, d.instance, w.log)
		normal.palace = palace
		if err != nil {
			return palace, fmt.Errorf("open private palace store: %w", err)
		}
	}
	palace := normal.palace
	if err := palace.EnsureAgentsDatabase(ctx); err != nil {
		return palace, err
	}
	ensureStandingAgentEntries(ctx, palace, w.log)
	migrateRetiredRoleTools(ctx, palace, w.log)
	return palace, nil
}

func (w *windowStartup) configureNormalPalace(d windowDeps, normal *windowNormal, palace *palacestore.Store) (*palacestore.IndexService, palaceComposition) {
	palace.ConfigureEmbedding(palacestore.EmbeddingConfig{OllamaURL: d.cfg.MemoryEmbeddingOllamaURL, Model: d.cfg.MemoryEmbeddingModel, KeepAlive: d.cfg.MemoryEmbeddingKeepAlive, TimeoutSeconds: d.cfg.MemoryEmbeddingTimeout})
	palace.SetEmbeddingConfigReader(func(ctx context.Context) (palacestore.EmbeddingConfig, error) {
		snapshot, err := d.configAuthority.Read(ctx)
		cfg := snapshot.Config
		return palacestore.EmbeddingConfig{Revision: snapshot.Revision, OllamaURL: cfg.MemoryEmbeddingOllamaURL, Model: cfg.MemoryEmbeddingModel, KeepAlive: cfg.MemoryEmbeddingKeepAlive, TimeoutSeconds: cfg.MemoryEmbeddingTimeout}, err
	})
	toolspalacememory.Register(w.registry, palace)
	toolspalacesemantic.Register(w.registry, palace)
	palaceIndex := palacestore.NewIndexService(w.ctx, palace)
	palaceSide := composeWindowPalace(w.registry, palace, palaceIndex, d, w.log)
	normal.palaceBootstrap = palaceSide.bootstrap
	// Save the index immediately so every later composition failure stops it.
	normal.palaceIndex = palaceIndex
	return palaceIndex, palaceSide
}

func (w *windowStartup) composeNormalLocalModels(d windowDeps) *onboardinglocal.Manager {
	localModels := onboardinglocal.New(w.ctx, func(readCtx context.Context) (uint64, string, error) {
		snapshot, readErr := d.configAuthority.Read(readCtx)
		return snapshot.Revision, snapshot.Config.MemoryEmbeddingOllamaURL, readErr
	}, w.log)
	localModels.SetTargetReader(func(readCtx context.Context, bindingID string) (uint64, string, string, error) {
		return resolveLocalModelTarget(readCtx, d.configAuthority, w.providers, bindingID, w.log)
	})
	if d.homes == nil {
		w.log.Error("embedding setup jobs unavailable", "module", "onboarding.local", "cause", "jobs_home_unavailable")
	} else if err := localModels.SetSetupJobStore(d.homes.Jobs); err != nil {
		w.log.Error("embedding setup jobs unavailable", "module", "onboarding.local", "error", err)
	} else if err := enableEmbeddingSetupJobs(w.jobFiles, localModels, d.homes.Jobs); err != nil {
		w.log.Error("embedding setup job lifecycle unavailable", "module", "onboarding.local", "error", err)
	}
	w.configureEmbeddingSetup(d, localModels)
	return localModels
}

func (w *windowStartup) finishNormalReady(d windowDeps, normal *windowNormal, usageMetadata map[seam.OpaqueID]seam.UsageBindingMetadata, globalWork seam.GlobalWorkReader) error {
	var err error
	normal.ready, err = buildHostReady(d, usageMetadata, w.registry.Definitions(), globalWork)
	if err != nil {
		return err
	}
	normal.ready.ImageImportAvailable, normal.ready.ToolFace, normal.ready.ToolFaces = true, toolFaceReadyState(normal.toolFace), toolFaceReadyStates(normal.toolFace)
	normal.ready.Endpoint, normal.ready.StandingRoute, normal.ready.Attachment = &w.surface.Endpoint, &w.surface.Route, &w.surface.Attachment
	return nil
}

func (w *windowStartup) bindNormalParentRuns(dagStore *dag.Store) {
	w.store.SetLiveParentRunReader(func(ctx context.Context, id seam.OpaqueID) ([]conversation.LiveParentRun, error) {
		runs, err := dagStore.LiveRunsParentedBy(ctx, id)
		out := make([]conversation.LiveParentRun, 0, len(runs))
		for _, run := range runs {
			out = append(out, conversation.LiveParentRun{Title: run.Title, State: run.State})
		}
		return out, err
	})
}

func (w *windowStartup) bindNormalPendingJobs(jobResults seam.JobResultOutbox) {
	w.store.SetPendingJobResultReader(func(ctx context.Context, id seam.OpaqueID) ([]string, error) {
		reader, ok := jobResults.(interface {
			PendingResultsForConversation(context.Context, seam.OpaqueID) ([]string, error)
		})
		if !ok {
			return nil, fmt.Errorf("durable job result reader is unavailable")
		}
		return reader.PendingResultsForConversation(ctx, id)
	})
}
