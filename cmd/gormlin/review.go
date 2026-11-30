package main

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/runartifacts"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolsreview "github.com/jeffpierce/gormlin/internal/tools/review"
	toolsrunartifacts "github.com/jeffpierce/gormlin/internal/tools/runartifacts"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// reviewComposition retains the stores and registrations across a composition retry.
// Construction reads no retained run: startReviewLoad (review_load.go) does, after the chat is published.
type reviewComposition struct {
	store         *review.Store
	artifacts     *runartifacts.Store
	feedback      *review.FeedbackAuthority
	hookInstalled bool
	registered    bool
}

func (w *windowStartup) composeReview(ctx context.Context, d windowDeps, workers *dag.Store, retained *reviewComposition) (*review.Host, *runartifacts.Store, error) {
	if !retained.registered {
		// The tool registry already resolved the workspace (one git subprocess, window.go);
		// composition carries it in windowDeps, so it is not resolved a second time here.
		if d.workspaceRoot == "" {
			return nil, nil, errors.New("review: the tool workspace was not resolved before review composition")
		}
		root := workspace.Root{Path: d.workspaceRoot, Source: d.workspaceSource}
		if retained.store == nil {
			retained.store = review.NewStore(d.homes, workers, w.log)
		}
		storeAuthority := retained.store
		storeAuthority.SetConversationStore(w.store)
		storeAuthority.SetWorktreeResolver(workers)
		workers.SetWorktreeCleanupReview(storeAuthority)
		workers.SetWorktreeOfferer(storeAuthority)
		// A rejected worker changeset frees its worktree; the branch stays for the record.
		if !retained.hookInstalled {
			if err := storeAuthority.SetRejectedProposalHook(func(ctx context.Context, p review.Proposal) error {
				if p.Worktree == nil {
					return nil
				}
				return workers.CleanupReleasedWorktree(ctx, p.RunID, p.TaskID, p.AttemptID, p.ID, *p.Worktree)
			}); err != nil {
				return nil, nil, err
			}
			retained.hookInstalled = true
		}
		storeAuthority.SetTaskTitleReader(workers)
		storeAuthority.SetRunOwnerTier(runOwnerTier(workers, d.configAuthority))
		store := storeAuthority.UseAgentNames(d.configAuthority)
		// The run artifacts read command jobs through the job authority's own store, so the archive is read once
		// per boot, not once per store (each jobs.Store keeps its own archived copy and warms it).
		commandJobs, shared := w.jobs.Store.(*jobs.Store)
		if !shared {
			w.log.Warn("run artifacts use their own command-job store", "module", "jobs", "cause", "the job authority's store is not a *jobs.Store",
				"effect", "the archived command jobs are read and kept twice")
		}
		retained.artifacts = runartifacts.NewStore(d.homes, *w.objects, commandJobs, workers, func() runartifacts.EditorConfig {
			snapshot := d.configAuthority.Current()
			executable, arguments, _ := editorCommand(w.log, snapshot.Config.EditorExecutable, snapshot.Config.EditorArguments, uint64(snapshot.Revision))
			return runartifacts.EditorConfig{Executable: executable, Arguments: arguments, Revision: uint64(snapshot.Revision)}
		}, w.log)
		artifacts := retained.artifacts
		artifacts.SetRunSources(runartifacts.OwnedRunSources{Runs: workers, Reviews: store, Log: w.log})
		store.SetRunReviewCatalog(artifacts)
		artifacts.SetReviewDiffReader(store)
		artifacts.SetAgentNameReader(d.configAuthority)
		artifacts.SetTranscriptReader(w.store)
		artifacts.SetTranscriptTargetResolver(workers)
		artifacts.SetCallerWriter(workers)
		w.registry.MustMountFamily(tools.DAGFamily, tools.Member{Prefix: "run_artifacts_", Def: toolsrunartifacts.Definition(), Handler: toolsrunartifacts.Handler(artifacts)})
		w.registry.MustMountFamily(tools.DAGFamily, tools.Member{Prefix: "review_", Def: toolsreview.Definition(), Handler: toolsreview.Handler(store, root, toolsreview.WorkerPolicy{Log: w.log})})
		retained.feedback = review.NewFeedbackAuthority(store, w.store, d.configAuthority.Read, w.ctx)
		retained.registered = true
	}
	store, artifacts := retained.store, retained.artifacts
	host, err := review.NewHostWithCoAuthors(w.ctx, store, func() review.EditorConfig {
		snapshot := d.configAuthority.Current()
		executable, arguments, _ := editorCommand(w.log, snapshot.Config.EditorExecutable, snapshot.Config.EditorArguments, uint64(snapshot.Revision))
		return review.EditorConfig{Executable: executable, Arguments: arguments, Revision: uint64(snapshot.Revision)}
	}, retained.feedback, func() []string {
		return append([]string(nil), d.configAuthority.Current().Config.ReviewCoAuthorLines...)
	})
	return host, artifacts, err
}

type workProducerFactory func(context.Context, context.Context, seam.WorkProducerIdentity) (*conversation.WorkProducer, error)

func withReviewFeedbackProducer(fallback workProducerFactory, host *review.Host) workProducerFactory {
	return func(ctx, lifetime context.Context, wanted seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
		if wanted.Kind != "review.feedback" {
			return fallback(ctx, lifetime, wanted)
		}
		producer, actual, err := host.OpenFeedbackProducer(ctx, lifetime, wanted.ResourceID)
		if err != nil {
			return nil, err
		}
		if actual != wanted {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "The review feedback producer no longer matches its retained work."}
		}
		return producer, nil
	}
}
