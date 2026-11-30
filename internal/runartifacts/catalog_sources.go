package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) readPublishedFiles(published []publishedVersion, readErr error, observations map[string]pathObservation, out *catalogSnapshot) error {
	if readErr != nil {
		return readErr
	}
	for _, item := range published {
		v := item.Version
		version, pub, location, intent, repo, path, commit, commitScope := string(v.ID), string(item.Publication), v.LocationID, v.Intent, v.Repository, v.Path, v.Commit, v.CommitScope
		created, task, attempt := v.Created.UTC().Format(time.RFC3339Nano), string(item.Task), string(item.Attempt)
		group, state := seam.RunArtifactOutside, "outside_by_design"
		var commitFact commitScopeFact
		branchCommit := false
		if intent == "outside" {
			group, state = seam.RunArtifactOutside, "outside_by_design"
		} else if commit != "" {
			fact, confirmed := confirmedCommitScope(commitScope, commit)
			if !confirmed {
				out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "publications", Identity: seam.OpaqueID(version), Code: "commit_association_unobserved"})
				continue
			}
			group, state = seam.RunArtifactCommitted, "committed"
			commitFact = fact
		} else {
			key := canonicalLocationID(repo, "workspace", path) + "\x00" + path
			observation, exists := observations[key]
			if !exists || !observation.Known {
				out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "publications", Identity: seam.OpaqueID(version), Code: "current_state_unobserved"})
				continue
			}
			if observation.BranchCommit != "" {
				group, state, commit = seam.RunArtifactCommitted, "committed", observation.BranchCommit
				branchCommit = true
			} else if !observation.Changed {
				continue
			} else {
				group, state = seam.RunArtifactUncommitted, "uncommitted"
			}
		}
		ref := sourceRef(seam.OpaqueID(version), "explicit_publication", seam.OpaqueID(pub), seam.OpaqueID(task), seam.OpaqueID(attempt), 1, created)
		sources := []seam.RunArtifactSourceRef{ref}
		if commit != "" {
			if branchCommit {
				sources = append(sources, sourceRef(seam.OpaqueID(version), "attempt_branch_commit", seam.OpaqueID(pub), seam.OpaqueID(task), seam.OpaqueID(attempt), 0, ""))
			} else {
				sources = append(sources, sourceRef(seam.OpaqueID(version), "git_reflog_commit", seam.OpaqueID(pub), seam.OpaqueID(task), seam.OpaqueID(attempt), 0, commitFact.ReflogAt.Format(time.RFC3339Nano)))
			}
		}
		file := seam.RunArtifactFile{ArtifactID: logicalArtifactID(location, path), Group: group, Kind: fileKind(path), LocationID: location, Repository: repo, Path: path, State: seam.RunArtifactState(state), ShortCommit: shortCommit(commit), VersionID: seam.OpaqueID(version), Sources: sources, Action: &seam.RunArtifactAction{Kind: "open", SourceID: ref.SourceID, VersionID: ref.SourceID}}
		out.Files = mergeFile(out.Files, file)
	}
	return nil
}

func (s *Store) readReviewProposals(ctx context.Context, run seam.OpaqueID, review *runReview, observations map[string]pathObservation, agentNames map[seam.OpaqueID]string, out *catalogSnapshot) error {
	if review.err != nil {
		return review.err
	}
	for _, row := range review.proposals {
		id, raw, state, revision, created := string(row.ID), row.SnapshotJSON, row.State, row.Revision, row.CreatedAt.UTC().Format(time.RFC3339Nano)
		var proposal catalogProposal
		if json.Unmarshal([]byte(raw), &proposal) != nil {
			return errors.New("review proposal snapshot is malformed")
		}
		name := agentNames[proposal.StandingAgentID]
		var legacyFallback *seam.RunArtifactSourceRef
		if proposal.RunSet == nil {
			ref := sourceRef(seam.OpaqueID(id), "review_proposal", seam.OpaqueID(id), proposal.TaskID, proposal.AttemptID, revision, created)
			legacyFallback = &ref
		}
		revertable, reason := proposal.revertable(state)
		s.logRevertOffer(ctx, run, seam.OpaqueID(id), state, revertable, reason)
		for _, rawFile := range proposal.Snapshot.Files {
			s.addCatalogProposalFile(ctx, review, seam.OpaqueID(id), state, revision, seam.OpaqueID(proposal.StandingAgentID), name, proposal.Snapshot.Repository, proposal.Snapshot.Digest, proposal.Snapshot.Digest, legacyFallback, rawFile.normalized(), state == "proposed", revertable && proposal.RunSet == nil, observations, out)
		}
		if proposal.RunSet != nil {
			for _, repository := range proposal.RunSet.Repositories {
				for _, sourceFile := range repository.Files {
					captured := normalizedProposalFile(repository.Snapshot.Files, sourceFile.Path)
					captured.Sources = sourceFile.Sources
					aggregateDiffQualified := aggregateLocationMatches(repository.Snapshot.Repository, repository.LocationID, sourceFile.Path)
					s.addCatalogProposalFile(ctx, review, seam.OpaqueID(id), state, revision, seam.OpaqueID(proposal.StandingAgentID), name, repository.Snapshot.Repository, repository.Snapshot.Digest, proposal.RunSet.Digest, nil, captured, aggregateDiffQualified, revertable, observations, out)
				}
			}
		}
	}
	return nil
}

func (s *Store) readLogExports(ctx context.Context, run seam.OpaqueID, principal string, out *catalogSnapshot) error {
	rows, err := s.sources.LogExports(ctx, principal, run)
	return s.logExportFiles(rows, err, run, out)
}

// logExportFiles lists the run's transition-log exports as evidence files.
func (s *Store) logExportFiles(rows []LogExportRow, err error, run seam.OpaqueID, out *catalogSnapshot) error {
	for _, row := range rows {
		command, receipt, path, created, revision := row.CommandID, row.ReceiptID, row.Path, row.CreatedAt.UTC().Format(time.RFC3339Nano), row.RunRevision
		// Each publication is an independently retained version even when two
		// exports contain identical bytes and therefore share one object path.
		location := digestString("dag-log" + receipt + path)
		ref := sourceRef(seam.OpaqueID(receipt), "dag_log_export", seam.OpaqueID(command), "", "", revision, created)
		// The stored object is named by its digest; the row and the file the
		// editor opens carry a readable name with the run revision it captured.
		name := fmt.Sprintf("transition-log-r%d-%s.json", revision, shortIdentity(seam.OpaqueID(receipt)))
		file := seam.RunArtifactFile{ArtifactID: logicalArtifactID(location, path), Group: seam.RunArtifactEvidence, Kind: "log", LocationID: location, Path: path, DisplayPath: name, State: "retained", VersionID: seam.OpaqueID(receipt), Sources: []seam.RunArtifactSourceRef{ref}, Action: &seam.RunArtifactAction{Kind: "open", SourceID: ref.SourceID, VersionID: ref.SourceID, Path: name}}
		out.Files = mergeFile(out.Files, file)
	}
	if errors.Is(err, dag.ErrLegacyLogExportsUnverified) {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "dag_logs", Code: "legacy_exports_unverified"})
		return nil
	}
	if errors.Is(err, dag.ErrLogExportTailIncomplete) {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "dag_logs", Identity: run, Code: "log_export_tail_incomplete"})
		return nil
	}
	return err
}

func (s *Store) readTranscriptExports(_ context.Context, run seam.OpaqueID, principal string, out *catalogSnapshot) error {
	for _, rec := range s.mem.transcriptExports(seam.OpaqueID(principal), run) {
		conversation, attempt, source, path, coverageRaw, created := string(rec.Resource), string(rec.Attempt), string(rec.Source), rec.Path, rec.Coverage, rec.Created.UTC().Format(time.RFC3339Nano)
		var coverage struct {
			Generation int `json:"generation"`
		}
		_ = json.Unmarshal([]byte(coverageRaw), &coverage)
		ref := sourceRef(seam.OpaqueID(source), "conversation_transcript", "", "", seam.OpaqueID(attempt), int64(coverage.Generation), created)
		resource := seam.RunArtifactResource{ResourceID: seam.OpaqueID(conversation), Kind: "transcript", Label: "Conversation transcript", Sources: []seam.RunArtifactSourceRef{ref}}
		out.Resources = mergeResource(out.Resources, resource)
		location := digestString("transcript" + conversation)
		artifact := logicalArtifactID(location, "transcript-"+shortIdentity(seam.OpaqueID(conversation))+".json")
		file := seam.RunArtifactFile{ArtifactID: artifact, Group: seam.RunArtifactEvidence, Kind: "log", LocationID: location, Path: path, DisplayPath: filepath.Base(path), State: "retained", VersionID: seam.OpaqueID(source), Sources: []seam.RunArtifactSourceRef{ref}, Action: &seam.RunArtifactAction{Kind: "open", SourceID: seam.OpaqueID(source), VersionID: seam.OpaqueID(source)}}
		out.Files = mergeFile(out.Files, file)
	}
	return nil
}

// jobOutputFiles lists the output of the run's command jobs as resources, and
// each exported output as an evidence file.
func (s *Store) jobOutputFiles(jobs []seam.JobRecord, err error, run seam.OpaqueID, principal string, out *catalogSnapshot) error {
	if err != nil {
		return err
	}
	for _, record := range jobs {
		if record.Output == nil {
			continue
		}
		job, attempt, coverage := string(record.JobID), string(record.JobAttemptID), record.Output
		resource := seam.RunArtifactResource{ResourceID: seam.OpaqueID(job), Kind: "job_output", Label: "Command output", Coverage: coverage, Sources: []seam.RunArtifactSourceRef{sourceRef(seam.OpaqueID(job), "job_output", "", "", seam.OpaqueID(attempt), 0, "")}}
		out.Resources = append(out.Resources, resource)
		export, exported := s.mem.export(seam.OpaqueID(principal), run, "job_output", seam.OpaqueID(job), seam.OpaqueID(attempt))
		if !exported {
			continue
		}
		artifact, source, path := string(export.Artifact), string(export.Source), export.Path
		state := "retained"
		var exit *int
		if export.ExitObserved && export.ExitCode != nil {
			n := *export.ExitCode
			exit = &n
			state = "command_exit"
		}
		location := digestString("evidence" + path)
		ref := sourceRef(seam.OpaqueID(source), "job_output_export", "", "", seam.OpaqueID(attempt), 0, "")
		file := seam.RunArtifactFile{ArtifactID: seam.OpaqueID(artifact), Group: seam.RunArtifactEvidence, Kind: "log", LocationID: location, Path: path, DisplayPath: filepath.Base(path), State: seam.RunArtifactState(state), ExitCode: exit, VersionID: seam.OpaqueID(source), Sources: []seam.RunArtifactSourceRef{ref}, Action: &seam.RunArtifactAction{Kind: "open", SourceID: seam.OpaqueID(source)}}
		out.Files = mergeFile(out.Files, file)
	}
	return nil
}

func mergeFile(files []seam.RunArtifactFile, item seam.RunArtifactFile) []seam.RunArtifactFile {
	for i := range files {
		if files[i].ArtifactID == item.ArtifactID {
			files[i].Sources = append(files[i].Sources, item.Sources...)
			files[i].AgentAttributions = mergeAgentAttributions(files[i].AgentAttributions, item.AgentAttributions)
			syncLegacyAgentName(&files[i])
			if groupPriority(item.Group) > groupPriority(files[i].Group) {
				files[i].Group, files[i].State, files[i].ShortCommit, files[i].ExitCode = item.Group, item.State, item.ShortCommit, item.ExitCode
				files[i].VersionID = item.VersionID
			}
			if item.Action != nil && item.Action.Kind == "diff" {
				files[i].Action = item.Action
			}
			return files
		}
	}
	item.AgentAttributions = mergeAgentAttributions(nil, item.AgentAttributions)
	syncLegacyAgentName(&item)
	return append(files, item)
}

func mergeAgentAttributions(existing, incoming []seam.RunArtifactAgentAttribution) []seam.RunArtifactAgentAttribution {
	sourcesByAgent := map[seam.OpaqueID]map[string]seam.RunArtifactSourceRef{}
	namesByAgent := map[seam.OpaqueID]map[string]bool{}
	for _, group := range [][]seam.RunArtifactAgentAttribution{existing, incoming} {
		for _, attribution := range group {
			if attribution.StandingAgentID == "" {
				continue
			}
			if sourcesByAgent[attribution.StandingAgentID] == nil {
				sourcesByAgent[attribution.StandingAgentID] = map[string]seam.RunArtifactSourceRef{}
				namesByAgent[attribution.StandingAgentID] = map[string]bool{}
			}
			if attribution.DisplayName != "" {
				namesByAgent[attribution.StandingAgentID][attribution.DisplayName] = true
			}
			for _, source := range attribution.Sources {
				encoded, _ := json.Marshal(source)
				sourcesByAgent[attribution.StandingAgentID][string(encoded)] = source
			}
		}
	}
	ids := make([]seam.OpaqueID, 0, len(sourcesByAgent))
	for id, sources := range sourcesByAgent {
		if len(sources) > 0 {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]seam.RunArtifactAgentAttribution, 0, len(ids))
	for _, id := range ids {
		keys := make([]string, 0, len(sourcesByAgent[id]))
		for key := range sourcesByAgent[id] {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		refs := make([]seam.RunArtifactSourceRef, 0, len(keys))
		for _, key := range keys {
			refs = append(refs, sourcesByAgent[id][key])
		}
		attribution := seam.RunArtifactAgentAttribution{StandingAgentID: id, Sources: refs}
		if names := namesByAgent[id]; len(names) == 1 {
			for name := range names {
				attribution.DisplayName = name
			}
		}
		out = append(out, attribution)
	}
	return out
}

func syncLegacyAgentName(file *seam.RunArtifactFile) {
	file.AgentName = ""
	if len(file.AgentAttributions) == 1 {
		file.AgentName = file.AgentAttributions[0].DisplayName
	}
}

func mergeResource(resources []seam.RunArtifactResource, item seam.RunArtifactResource) []seam.RunArtifactResource {
	for i := range resources {
		if resources[i].ResourceID == item.ResourceID && resources[i].Kind == item.Kind {
			resources[i].Sources = append(resources[i].Sources, item.Sources...)
			return resources
		}
	}
	return append(resources, item)
}

func groupPriority(group seam.RunArtifactGroup) int {
	switch group {
	case seam.RunArtifactUncommitted:
		return 4
	case seam.RunArtifactCommitted:
		return 3
	case seam.RunArtifactOutside:
		return 2
	case seam.RunArtifactEvidence:
		return 1
	default:
		return 0
	}
}
