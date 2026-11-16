package runartifacts

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type catalogProposal struct {
	TaskID          seam.OpaqueID           `json:"task_id"`
	AttemptID       seam.OpaqueID           `json:"attempt_id"`
	StandingAgentID seam.OpaqueID           `json:"standing_agent_id"`
	Snapshot        catalogProposalSnapshot `json:"snapshot"`
	RunSet          *catalogProposalRunSet  `json:"run_set"`
	// Worktree is present when the change was made in a worker worktree and
	// landed as a merge onto the base branch.
	Worktree json.RawMessage `json:"worktree,omitempty"`
}

// revertable says whether the review host reverts this landed change, by the
// rule its revert admission applies: a worktree change landed as a merge and
// is not reverted there; a whole-run change reverts while landed, partly
// landed or partly reverted; a single change reverts while landed.
func (p catalogProposal) revertable(state string) (bool, string) {
	switch {
	case len(p.Worktree) > 0 && string(p.Worktree) != "null":
		return false, "worktree_merge"
	case p.RunSet != nil:
		ok := state == "landed" || state == "partially_landed" || state == "partially_reverted" || state == "revert_interrupted"
		return ok, "whole_run_" + state
	default:
		return state == "landed", "change_" + state
	}
}

type catalogProposalSnapshot struct {
	Repository string                `json:"repository"`
	Digest     string                `json:"digest"`
	Files      []catalogProposalFile `json:"files"`
}

type catalogProposalRunSet struct {
	Digest       string                      `json:"digest"`
	Repositories []catalogProposalRepository `json:"repositories"`
}

type catalogProposalRepository struct {
	LocationID string                     `json:"location_id"`
	Snapshot   catalogProposalSnapshot    `json:"snapshot"`
	Files      []seam.RunReviewFileSource `json:"files"`
}

type catalogProposalImage struct {
	Exists bool   `json:"exists"`
	SHA256 string `json:"sha256"`
	Mode   string `json:"mode"`
}

type catalogProposalFile struct {
	Path         string                          `json:"path"`
	Disposition  string                          `json:"disposition"`
	BeforeSHA256 string                          `json:"before_sha256"`
	AfterSHA256  string                          `json:"after_sha256"`
	BeforeMode   string                          `json:"before_mode"`
	AfterMode    string                          `json:"after_mode"`
	Sources      []seam.RunReviewSourceReference `json:"sources,omitempty"`
	Before       *catalogProposalImage           `json:"before,omitempty"`
	After        *catalogProposalImage           `json:"after,omitempty"`
}

func aggregateLocationMatches(repository, location, path string) bool {
	return repository != "" && location != "" && location == canonicalLocationID(repository, "workspace", path)
}

func (f catalogProposalFile) normalized() seam.ReviewFile {
	out := seam.ReviewFile{Path: f.Path, Disposition: seam.ReviewDisposition(f.Disposition), BeforeSHA256: f.BeforeSHA256, AfterSHA256: f.AfterSHA256, BeforeMode: f.BeforeMode, AfterMode: f.AfterMode, Sources: f.Sources}
	if f.Before != nil {
		if out.BeforeSHA256 == "" {
			out.BeforeSHA256 = f.Before.SHA256
		}
		if out.BeforeMode == "" {
			out.BeforeMode = f.Before.Mode
		}
	}
	if f.After != nil {
		if out.AfterSHA256 == "" {
			out.AfterSHA256 = f.After.SHA256
		}
		if out.AfterMode == "" {
			out.AfterMode = f.After.Mode
		}
	}
	if out.Disposition == "" {
		switch {
		case f.Before != nil && !f.Before.Exists && f.After != nil && f.After.Exists:
			out.Disposition = "added"
		case f.Before != nil && f.Before.Exists && f.After != nil && !f.After.Exists:
			out.Disposition = "deleted"
		case out.BeforeSHA256 != out.AfterSHA256 || out.BeforeMode != out.AfterMode:
			out.Disposition = "modified"
		default:
			out.Disposition = "unchanged"
		}
	}
	return out
}

func (s *Store) addCatalogProposalFile(ctx context.Context, review *runReview, proposal seam.OpaqueID, state string, revision int64, standingAgentID seam.OpaqueID, agentName, repository, snapshotDigest, reviewDigest string, fallback *seam.RunArtifactSourceRef, file seam.ReviewFile, diffEligible, revertable bool, observations map[string]pathObservation, out *catalogSnapshot) {
	location := canonicalLocationID(repository, "workspace", file.Path)
	group, fileState, commit, landingRef := proposalFileState(ctx, review, proposal, state, repository, location, snapshotDigest, reviewDigest, file.Path, reviewFileChanged(file), observations, out)
	if group == "" {
		return
	}
	attributionRefs := catalogProposalSources(file.Sources, fallback)
	refs := append([]seam.RunArtifactSourceRef{}, attributionRefs...)
	if landingRef != nil {
		refs = append(refs, *landingRef)
	}
	refs = append(refs, proposalInverseRefs(ctx, review, proposal, repository, location, snapshotDigest, revision)...)
	item := seam.RunArtifactFile{ArtifactID: logicalArtifactID(location, file.Path), Group: group, Kind: fileKind(file.Path), LocationID: location, Repository: repository, Path: file.Path, State: seam.RunArtifactState(fileState), ShortCommit: shortCommit(commit), Sources: refs}
	if standingAgentID != "" && len(attributionRefs) > 0 {
		item.AgentAttributions = []seam.RunArtifactAgentAttribution{{StandingAgentID: standingAgentID, DisplayName: agentName, Sources: append([]seam.RunArtifactSourceRef{}, attributionRefs...)}}
	}
	if diffEligible && group == seam.RunArtifactUncommitted && proposalDiffMatches(observations, repository, file.Path, file.AfterSHA256, string(file.Disposition)) {
		item.Action = &seam.RunArtifactAction{Kind: "diff", SourceID: proposal, ProposalID: proposal, Revision: revision, Digest: reviewDigest, Path: file.Path, LocationID: location}
	} else if group == seam.RunArtifactCommitted {
		item.VersionID = proposal
		item.Action = &seam.RunArtifactAction{Kind: "open", SourceID: proposal, VersionID: proposal, ProposalID: proposal, Revision: revision, Digest: reviewDigest, Path: file.Path, LocationID: location}
	}
	out.Files = mergeFile(out.Files, item)
	if group == seam.RunArtifactCommitted && revertable {
		offerRevert(out.Files, item.ArtifactID, seam.RunArtifactRevert{ProposalID: proposal, Revision: revision, Digest: reviewDigest})
	}
}

// offerRevert puts the revert of a landed change on its committed row. A row
// whose Open shows another change keeps that change's revert, so both
// actions on one row always name the same change.
func offerRevert(files []seam.RunArtifactFile, artifact seam.OpaqueID, revert seam.RunArtifactRevert) {
	for i := range files {
		if files[i].ArtifactID != artifact {
			continue
		}
		if files[i].Group == seam.RunArtifactCommitted && files[i].Revert == nil && files[i].Action != nil && files[i].Action.ProposalID == revert.ProposalID {
			files[i].Revert = &revert
		}
		return
	}
}

// logRevertOffer records whether a proposal's committed rows offer a revert and why.
func (s *Store) logRevertOffer(ctx context.Context, run, proposal seam.OpaqueID, state string, revertable bool, reason string) {
	if state == "proposed" {
		return
	}
	s.log.DebugContext(ctx, "run artifact revert offer", "run_id", run, "proposal_id", proposal, "state", state, "offered", revertable, "reason", reason)
}

func catalogProposalSources(sources []seam.RunReviewSourceReference, fallback *seam.RunArtifactSourceRef) []seam.RunArtifactSourceRef {
	refs := make([]seam.RunArtifactSourceRef, 0, len(sources)+1)
	for _, ref := range sources {
		refs = append(refs, ref.RunArtifactSourceRef)
	}
	if len(refs) == 0 && fallback != nil {
		refs = append(refs, *fallback)
	}
	return refs
}

func normalizedProposalFile(files []catalogProposalFile, path string) seam.ReviewFile {
	for _, file := range files {
		if file.Path == path {
			return file.normalized()
		}
	}
	return seam.ReviewFile{Path: path}
}
