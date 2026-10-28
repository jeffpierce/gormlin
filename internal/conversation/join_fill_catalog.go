package conversation

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Catalog reads over the conversation transcripts. A conversation's owner,
// title, lineage and heads are fact lines in its transcript file; the model
// choice is one too. The principal is the process's single live principal.
// Rollover lookups over the context hub are in catalog_rollover_lookup.go.

func conversationRootMissing(id seam.OpaqueID) error {
	return catalogError(seam.CodeConversationMissing, "conversation_root_missing", "The exact conversation "+string(id)+" has no saved owner.")
}

// listConversationFacts lists every conversation transcript's facts. A
// transcript file with no owner fact is not a conversation; it is reported.
func listConversationFacts(ctx context.Context) ([]conversationFacts, error) {
	files, err := settledFiles()
	if err != nil {
		return nil, err
	}
	ids, err := files.ConversationIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]conversationFacts, 0, len(ids))
	for _, id := range ids {
		facts, err := conversationFactsFrom(ctx, files, seam.OpaqueID(id))
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Type == "conversation_root_missing" {
			slog.Default().Warn("conversation catalog: transcript has no owner fact", "module", string(seam.ModuleConversation),
				"conversation_id", id)
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, facts)
	}
	slog.Default().Debug("conversation catalog: transcripts listed", "module", string(seam.ModuleConversation),
		"transcripts", len(ids), "conversations", len(out))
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

func conversationFactsFrom(ctx context.Context, files *TranscriptFiles, id seam.OpaqueID) (conversationFacts, error) {
	var root ConversationRoot
	found, err := files.ReadFact(ctx, string(id), factRoot, &root)
	if err != nil {
		return conversationFacts{}, err
	}
	if !found {
		return conversationFacts{}, conversationRootMissing(id)
	}
	head, err := transcriptHead(ctx, files, string(id))
	var missing *NotFoundError
	if errors.As(err, &missing) {
		return conversationFacts{}, catalogError(seam.CodeConversationMissing, "conversation_head_missing", "The exact conversation has no saved head.")
	}
	if err != nil {
		return conversationFacts{}, err
	}
	var meta ConversationMeta
	if found, err = files.ReadFact(ctx, string(id), factMeta, &meta); err != nil {
		return conversationFacts{}, err
	}
	if !found || meta.RootID == "" {
		return conversationFacts{}, catalogError(seam.CodeConversationMissing, "conversation_meta_missing", "The exact conversation has no saved title or lineage.")
	}
	out := conversationFacts{ConversationID: id, StandingAgentID: seam.OpaqueID(root.StandingAgentID),
		HeadID: seam.OpaqueID(head.HeadID), Generation: int(head.Generation), CreatedAt: root.CreatedAt,
		Title: meta.Title, TitleSource: meta.TitleSource, MetadataRevision: meta.Revision, Root: seam.OpaqueID(meta.RootID)}
	if meta.ParentID != "" {
		parent := seam.OpaqueID(meta.ParentID)
		out.Parent = &parent
	}
	if meta.BranchHeadID != "" {
		branchHead := seam.OpaqueID(meta.BranchHeadID)
		out.BranchHead = &branchHead
	}
	return out, nil
}

// setConversationLineage appends the lineage fact line (root, parent, branch head).
func setConversationLineage(ctx context.Context, id, root, parent, branchHead seam.OpaqueID) error {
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

// headAtGeneration names the head committed at a past generation.
func headAtGeneration(ctx context.Context, conversation seam.OpaqueID, generation int) (seam.OpaqueID, error) {
	files, err := settledFiles()
	if err != nil {
		return "", err
	}
	heads, err := headHistory(ctx, files, conversation)
	if err != nil {
		return "", err
	}
	for i := len(heads) - 1; i >= 0; i-- {
		if heads[i].Generation == int64(generation) {
			return seam.OpaqueID(heads[i].HeadID), nil
		}
	}
	slog.Default().Info("conversation: no head at generation", "module", string(seam.ModuleConversation),
		"conversation_id", conversation, "generation", generation, "heads", len(heads))
	return "", catalogError(seam.CodeProtocolUnqualified, "branch_point_missing", "The chosen message has no saved head to branch from.")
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

// activeConfigRevision is the configuration revision the running product holds.
func activeConfigRevision(context.Context) (uint64, error) {
	authority := hub.standingAuthority()
	if authority == nil {
		return 0, errors.New("conversation: no configuration authority is installed (SetStandingAgentAuthority was not called)")
	}
	return authority.Current().Revision, nil
}

// hostPrincipal is the single principal of this process. The first endpoint
// creates it; a reader that comes first (headless work) creates it instead,
// and the endpoint then shares it.
func hostPrincipal() seam.OpaqueID {
	live.mu.Lock()
	minted := live.principal == ""
	if minted {
		live.principal = seam.NewOpaqueID()
	}
	principal := live.principal
	live.mu.Unlock()
	if minted {
		slog.Default().Info("conversation: principal created", "module", string(seam.ModuleConversation),
			"principal_id", principal, "reason", "read_before_first_endpoint")
	}
	return principal
}

// joinCurrentPrincipal: the host's single principal id.
func joinCurrentPrincipal(context.Context) (seam.OpaqueID, error) { return hostPrincipal(), nil }

// conversationPrincipalID: the single principal of this installation.
func conversationPrincipalID(context.Context) (seam.OpaqueID, error) { return hostPrincipal(), nil }

// joinPrincipalID is the single conversation principal.
func joinPrincipalID(context.Context) (seam.OpaqueID, error) { return hostPrincipal(), nil }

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
func newestCheckpointGeneration(_ context.Context, source seam.OpaqueID, through int) (int, error) {
	return latestCheckpointGeneration(source, through), nil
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

// joinHeadRetained reports whether the exact head and generation exist.
func joinHeadRetained(ctx context.Context, coordinate seam.ConversationCoordinate) (bool, error) {
	_, found, err := retainedHead(ctx, coordinate)
	return found, err
}

// retainedHead finds the exact committed head of a coordinate.
func retainedHead(ctx context.Context, coordinate seam.ConversationCoordinate) (Head, bool, error) {
	files, err := settledFiles()
	if err != nil {
		return Head{}, false, err
	}
	heads, err := headHistory(ctx, files, coordinate.ConversationID)
	if err != nil {
		return Head{}, false, err
	}
	for _, head := range heads {
		if head.HeadID == string(coordinate.HeadID) && head.Generation == int64(coordinate.Generation) {
			return head, true, nil
		}
	}
	return Head{}, false, nil
}

// joinLatestHead returns the newest head of a conversation.
func joinLatestHead(ctx context.Context, id seam.OpaqueID) (seam.OpaqueID, int, error) {
	files, err := settledFiles()
	if err != nil {
		return "", 0, err
	}
	head, err := transcriptHead(ctx, files, string(id))
	var missing *NotFoundError
	if errors.As(err, &missing) {
		return "", 0, catalogError(seam.CodeConversationMissing, "conversation_head_missing", "The exact conversation has no saved head.")
	}
	if err != nil {
		return "", 0, err
	}
	return seam.OpaqueID(head.HeadID), int(head.Generation), nil
}
