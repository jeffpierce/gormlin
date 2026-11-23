package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Catalog reads over the conversation transcripts. A conversation's owner,
// title, lineage and heads are fact lines in its transcript file; the model
// choice is one too. The principal is the process's single live principal.
// Rollover lookups over the context hub are in catalog_rollover_lookup.go.

// ownerlessReported holds the transcript ids already reported as having no
// owner fact, bounded by the number of transcript files.
var ownerlessReported sync.Map

// unreadableReported holds the transcript ids already reported as unreadable,
// bounded by the number of transcript files.
var unreadableReported sync.Map

func conversationRootMissing(id seam.OpaqueID) error {
	return catalogError(seam.CodeConversationMissing, "conversation_root_missing", "The exact conversation "+string(id)+" has no saved owner.")
}

// listConversationFacts lists every conversation transcript's facts. A
// transcript file with no owner fact is not a conversation; it is reported.
func listConversationFacts(ctx context.Context) ([]conversationFacts, error) {
	return listConversationFactsTraced(ctx, nil)
}

// listConversationFactsTraced is listConversationFacts counting, in trace,
// what it did with each transcript. The directory is listed every time, so a
// transcript another process added or removed is in or out of the next list.
// A conversation this process holds parsed is answered from the facts kept
// on its lines; every other one from its saved summary, made from its
// transcript when missing or out of date (transcript_summary_book.go).
func listConversationFactsTraced(ctx context.Context, trace *catalogTrace) ([]conversationFacts, error) {
	files, err := settledFiles()
	if err != nil {
		return nil, err
	}
	rebuiltBefore := files.book().rebuiltTotal()
	entries, err := files.summaries(ctx)
	if err != nil {
		return nil, err
	}
	if trace != nil {
		trace.listed = len(entries)
		trace.loaded += files.book().rebuiltTotal() - rebuiltBefore
	}
	out := make([]conversationFacts, 0, len(entries))
	for _, entry := range entries {
		id := entry.id
		facts, open, err := files.openFacts(seam.OpaqueID(id), trace)
		if !open {
			facts, err = entry.sum.listFacts()
			if trace != nil {
				trace.summaries++
			}
		}
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing {
			// One transcript that does not state a conversation is reported
			// (once per file per process) and left out; it never hides the
			// rest of the list.
			if _, seen := ownerlessReported.LoadOrStore(id, true); !seen {
				slog.Default().Warn("conversation catalog: transcript does not state a conversation; it is not listed", "effect", "the conversation is not listed", "module", string(seam.ModuleConversation),
					"conversation_id", id, "cause", typed.UnderlyingCause.Type)
			}
			continue
		}
		if err != nil && ctx.Err() == nil {
			// One conversation whose transcript cannot be read is reported with
			// its cause (once per file per process) and left out; it never
			// hides the rest of the list.
			if _, seen := unreadableReported.LoadOrStore(id, true); !seen {
				slog.Default().Warn("conversation catalog: transcript could not be read; it is not listed", "effect", "the conversation is not listed", "module", string(seam.ModuleConversation),
					"conversation_id", id, "error_type", fmt.Sprintf("%T", err), "cause", err.Error())
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list conversation %s: %w", id, err)
		}
		out = append(out, facts)
	}
	slog.Default().Debug("conversation catalog: transcripts listed", "module", string(seam.ModuleConversation),
		"transcripts", len(entries), "conversations", len(out))
	return out, nil
}

// readConversationFacts reads one conversation's facts.
func readConversationFacts(ctx context.Context, id seam.OpaqueID) (conversationFacts, error) {
	files, err := settledFiles()
	if err != nil {
		return conversationFacts{}, err
	}
	return conversationFactsFrom(ctx, files, id)
}

// conversationFactsFrom reads one conversation's facts from files (the active
// folder or the archive view): owner, head, title and lineage, last turn.
func conversationFactsFrom(ctx context.Context, files *TranscriptFiles, id seam.OpaqueID) (conversationFacts, error) {
	return files.conversationFacts(ctx, id, nil)
}

// setConversationLineage appends the lineage fact line (root, parent, branch head).
func setConversationLineage(ctx context.Context, id, root, parent, branchHead seam.OpaqueID) (err error) {
	defer func() {
		if err == nil {
			hub.bumpCatalog(ctx) // the list groups by lineage; pushed after the metadata lock is released
		}
	}()
	conversationMetadataMu.Lock()
	defer conversationMetadataMu.Unlock()
	meta, err := readConversationMeta(ctx, id)
	if err != nil {
		return err
	}
	files, err := settledFiles()
	if err != nil {
		return err
	}
	meta.RootID, meta.ParentID, meta.BranchHeadID = string(root), string(parent), string(branchHead)
	if err := files.AppendFact(ctx, string(id), factMeta, meta); err != nil {
		return err
	}
	slog.Default().Info("conversation lineage set", "module", string(seam.ModuleConversation), "conversation_id", id,
		"root_conversation_id", root, "parent_conversation_id", parent, "branch_head_id", branchHead)
	return nil
}

// appendConversationFact appends one fact line (name plus JSON body) to the
// conversation's transcript. The last line of a name wins on read.
func appendConversationFact(ctx context.Context, conversationID, name string, value any) error {
	files, err := settledFiles()
	if err != nil {
		return err
	}
	return files.AppendFact(ctx, conversationID, name, value)
}

// lastConversationFact decodes the last fact line of a name into v.
func lastConversationFact(ctx context.Context, conversationID, name string, v any) (bool, error) {
	files, err := settledFiles()
	if err != nil {
		return false, err
	}
	return files.ReadFact(ctx, conversationID, name, v)
}

// conversationPrincipalID: the single principal of this installation.
func conversationPrincipalID(context.Context) (seam.OpaqueID, error) { return processPrincipal() }

// joinStandingAgentExists: nil when the standing agent is defined in the Palace.
func joinStandingAgentExists(ctx context.Context, id seam.OpaqueID) error {
	authority := hub.standingAuthority()
	if authority == nil {
		return errors.New("conversation: no configuration authority is installed to resolve standing agent " + string(id))
	}
	_, err := authority.ResolveStandingAgent(ctx, seam.ConfigRevision{}, id)
	return err
}

// joinConversationRoot: root conversation id of a conversation.
func joinConversationRoot(ctx context.Context, id seam.OpaqueID) (seam.OpaqueID, error) {
	meta, err := readConversationMeta(ctx, id)
	if err != nil {
		return "", err
	}
	if meta.RootID == "" {
		return "", catalogError(seam.CodeConversationMissing, "conversation_meta_missing", "The exact conversation has no saved root.")
	}
	return seam.OpaqueID(meta.RootID), nil
}

// joinSetChildLineage writes root/parent/branch-head facts onto a new child.
func joinSetChildLineage(ctx context.Context, child, root, parent, branchHead seam.OpaqueID) error {
	return setConversationLineage(ctx, child, root, parent, branchHead)
}

// conversationOwner is the standing agent named by the conversation's root fact.
func conversationOwner(ctx context.Context, id seam.OpaqueID) (seam.OpaqueID, error) {
	files, err := settledFiles()
	if err != nil {
		return "", err
	}
	var root ConversationRoot
	found, err := files.ReadFact(ctx, string(id), factRoot, &root)
	if err != nil {
		return "", err
	}
	if !found {
		return "", conversationRootMissing(id)
	}
	return seam.OpaqueID(root.StandingAgentID), nil
}

// joinConversationStandingAgent: standing agent of a conversation.
func joinConversationStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.OpaqueID, error) {
	return conversationOwner(ctx, id)
}

// joinStandingAgent returns the standing agent owning a conversation.
func joinStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.OpaqueID, error) {
	return conversationOwner(ctx, id)
}

// joinConversationMeta: title, metadata revision and parent of a conversation.
func joinConversationMeta(ctx context.Context, id seam.OpaqueID) (string, int64, string, error) {
	meta, err := readConversationMeta(ctx, id)
	if err != nil {
		return "", 0, "", err
	}
	return meta.Title, meta.Revision, meta.ParentID, nil
}

// joinSetChildWorkspace seeds a fresh child's workspace selection (revision 1).
func joinSetChildWorkspace(_ context.Context, child seam.OpaqueID, path string) error {
	return hub.setWorkspace(child, workspaceEntry{Path: path, Revision: 1})
}

// newestCheckpointGeneration is the newest checkpointed generation at or before through.
func newestCheckpointGeneration(ctx context.Context, source seam.OpaqueID, through int) (int, error) {
	current, err := readCoordinate(ctx, source)
	if err != nil {
		return 0, err
	}
	hub.mu.Lock()
	homes, log := hub.dataHomes, hub.log
	hub.mu.Unlock()
	s := &Store{homes: homes, log: log}
	cp, err := s.selectContextCheckpoint(ctx, current, through, "")
	if err != nil {
		return 0, err
	}
	if cp == nil {
		return 0, nil
	}
	return cp.CoveredGeneration, nil
}

// savedBranchChoice is the saved route choice of a conversation, nil when none.
func savedBranchChoice(ctx context.Context, conversationID seam.OpaqueID) (*seam.RouteModelIntent, error) {
	choice, found, err := loadConversationChoice(ctx, conversationID)
	if err != nil || !found || choice.route == nil {
		return nil, err
	}
	copied := *choice.route
	return &copied, nil
}

// joinRouteModelChoice reads a conversation's saved route/model choice.
func joinRouteModelChoice(ctx context.Context, conversationID seam.OpaqueID) (seam.RouteModelIntent, bool, error) {
	choice, err := savedBranchChoice(ctx, conversationID)
	if err != nil || choice == nil {
		return seam.RouteModelIntent{}, false, err
	}
	return *choice, true, nil
}
