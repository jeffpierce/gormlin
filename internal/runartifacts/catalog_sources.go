package runartifacts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) readPublishedFiles(ctx context.Context, tx *ledger.WriteTx, snapshot, run seam.OpaqueID, principal string, observations map[string]pathObservation, out *catalogSnapshot) error {
	rows, err := tx.Query(ctx, `SELECT v.version_id,v.publication_id,v.location_id,v.location_intent,v.repository,v.path,v.commit_id,v.commit_scope_json,v.object_digest,v.created_at,p.task_id,p.attempt_id
	 FROM run_artifact_file_versions v JOIN run_artifact_publications p ON p.publication_id=v.publication_id WHERE p.principal_id=? AND p.run_id=? ORDER BY v.created_at,v.ordinal`, principal, string(run))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var version, pub, location, intent, repo, path, commit, commitScope, digest, created, task, attempt string
		if err = rows.Scan(&version, &pub, &location, &intent, &repo, &path, &commit, &commitScope, &digest, &created, &task, &attempt); err != nil {
			return err
		}
		group, state := seam.RunArtifactOutside, "outside_by_design"
		var commitFact commitScopeFact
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
			if !observation.Changed {
				continue
			}
			group, state = seam.RunArtifactUncommitted, "uncommitted"
		}
		ref := sourceRef(seam.OpaqueID(version), "explicit_publication", seam.OpaqueID(pub), seam.OpaqueID(task), seam.OpaqueID(attempt), 1, created)
		sources := []seam.RunArtifactSourceRef{ref}
		if commit != "" {
			sources = append(sources, sourceRef(seam.OpaqueID(version), "git_reflog_commit", seam.OpaqueID(pub), seam.OpaqueID(task), seam.OpaqueID(attempt), 0, commitFact.ReflogAt.Format(time.RFC3339Nano)))
		}
		file := seam.RunArtifactFile{ArtifactID: logicalArtifactID(location, path), Group: group, Kind: fileKind(path), LocationID: location, Repository: repo, Path: path, State: state, ShortCommit: shortCommit(commit), VersionID: seam.OpaqueID(version), Sources: sources, Action: &seam.RunArtifactAction{Kind: "open", SourceID: ref.SourceID, VersionID: ref.SourceID}}
		out.Files = mergeFile(out.Files, file)
	}
	return rows.Err()
}

func (s *Store) readReviewProposals(ctx context.Context, tx *ledger.WriteTx, run seam.OpaqueID, principal string, observations map[string]pathObservation, agentNames map[seam.OpaqueID]string, out *catalogSnapshot) error {
	rows, err := tx.Query(ctx, `SELECT proposal_id,snapshot_json,state,revision,created_at FROM review_proposals WHERE principal_id=? AND run_id=? ORDER BY created_at,proposal_id`, principal, string(run))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, state, created, raw string
		var revision int64
		if err = rows.Scan(&id, &raw, &state, &revision, &created); err != nil {
			return err
		}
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
		for _, rawFile := range proposal.Snapshot.Files {
			s.addCatalogProposalFile(ctx, tx, seam.OpaqueID(id), state, revision, name, proposal.Snapshot.Repository, proposal.Snapshot.Digest, proposal.Snapshot.Digest, legacyFallback, rawFile.normalized(), state == "proposed", observations, out)
		}
		if proposal.RunSet != nil {
			for _, repository := range proposal.RunSet.Repositories {
				for _, sourceFile := range repository.Files {
					captured := normalizedProposalFile(repository.Snapshot.Files, sourceFile.Path)
					captured.Sources = sourceFile.Sources
					aggregateDiffQualified := aggregateLocationMatches(repository.Snapshot.Repository, repository.LocationID, sourceFile.Path)
					s.addCatalogProposalFile(ctx, tx, seam.OpaqueID(id), state, revision, name, repository.Snapshot.Repository, repository.Snapshot.Digest, proposal.RunSet.Digest, nil, captured, aggregateDiffQualified, observations, out)
				}
			}
		}
	}
	return rows.Err()
}

func (s *Store) readLogExports(ctx context.Context, tx *ledger.WriteTx, run seam.OpaqueID, principal string, out *catalogSnapshot) error {
	rows, err := tx.Query(ctx, `SELECT command_id,receipt_id,path,digest,created_at,run_revision FROM dag_log_exports WHERE principal_id=? AND run_id=? ORDER BY created_at,command_id`, principal, string(run))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var command, receipt, path, digest, created string
		var revision int64
		if err = rows.Scan(&command, &receipt, &path, &digest, &created, &revision); err != nil {
			return err
		}
		location := digestString("dag-log" + path)
		ref := sourceRef(seam.OpaqueID(receipt), "dag_log_export", seam.OpaqueID(command), "", "", revision, created)
		file := seam.RunArtifactFile{ArtifactID: logicalArtifactID(location, path), Group: seam.RunArtifactEvidence, Kind: "log", LocationID: location, Path: path, DisplayPath: filepath.Base(path), State: "retained", VersionID: seam.OpaqueID(receipt), Sources: []seam.RunArtifactSourceRef{ref}, Action: &seam.RunArtifactAction{Kind: "open", SourceID: ref.SourceID, VersionID: ref.SourceID}}
		out.Files = mergeFile(out.Files, file)
	}
	return rows.Err()
}

func (s *Store) readTranscriptExports(ctx context.Context, tx *ledger.WriteTx, run seam.OpaqueID, principal string, out *catalogSnapshot) error {
	rows, err := tx.Query(ctx, `SELECT resource_id,attempt_id,source_id,path,coverage_json,created_at FROM run_artifact_evidence_exports WHERE principal_id=? AND run_id=? AND resource_kind='transcript' ORDER BY created_at DESC,resource_id,attempt_id`, principal, string(run))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var conversation, attempt, source, path, coverageRaw, created string
		if err = rows.Scan(&conversation, &attempt, &source, &path, &coverageRaw, &created); err != nil {
			return err
		}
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
	return rows.Err()
}

func (s *Store) readJobOutputs(ctx context.Context, tx *ledger.WriteTx, run seam.OpaqueID, principal string, out *catalogSnapshot) error {
	rows, err := tx.Query(ctx, `SELECT j.job_id,j.job_attempt_id,c.durable_through,c.retained_bytes,c.dropped_bytes,c.reserved_bytes,c.reserved_chunks,c.closed,c.drain_complete,c.unknown_tail,c.loss_reasons_json
	 FROM command_jobs j JOIN command_job_output_captures c ON c.job_id=j.job_id AND c.job_attempt_id=j.job_attempt_id WHERE j.principal_id=? AND json_extract(j.producer_json,'$.upstream.run_id')=? ORDER BY j.created_at,j.job_id`, principal, string(run))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var job, attempt, reasons string
		var durable, retained, dropped, reserved, reservedChunks int64
		var closed, drained, unknown int
		if err = rows.Scan(&job, &attempt, &durable, &retained, &dropped, &reserved, &reservedChunks, &closed, &drained, &unknown, &reasons); err != nil {
			return err
		}
		var loss []string
		_ = json.Unmarshal([]byte(reasons), &loss)
		target := seam.JobTarget{JobID: seam.OpaqueID(job), JobAttemptID: seam.OpaqueID(attempt)}
		coverage := &seam.JobOutputCoverage{JobTarget: target, DurableThrough: durable, RetainedBytes: retained, DroppedBytes: dropped, ReservedBytes: reserved, ReservedChunks: reservedChunks, Closed: closed != 0, DrainComplete: drained != 0, UnknownTail: unknown != 0, LossReasons: loss}
		resource := seam.RunArtifactResource{ResourceID: seam.OpaqueID(job), Kind: "job_output", Label: "Command output", Coverage: coverage, Sources: []seam.RunArtifactSourceRef{sourceRef(seam.OpaqueID(job), "job_output", "", "", seam.OpaqueID(attempt), 0, "")}}
		out.Resources = append(out.Resources, resource)
		var artifact, source, path, objectDigest, media string
		var size int64
		var code sql.NullInt64
		var exitObserved int
		err = tx.QueryRow(ctx, `SELECT artifact_id,source_id,path,object_digest,object_media_type,object_size,exit_observed,exit_code FROM run_artifact_evidence_exports WHERE principal_id=? AND run_id=? AND resource_kind='job_output' AND resource_id=? AND attempt_id=?`, principal, string(run), job, attempt).Scan(&artifact, &source, &path, &objectDigest, &media, &size, &exitObserved, &code)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		state := "retained"
		var exit *int
		if exitObserved != 0 && code.Valid {
			n := int(code.Int64)
			exit = &n
			state = "command_exit"
		}
		location := digestString("evidence" + path)
		ref := sourceRef(seam.OpaqueID(source), "job_output_export", "", "", seam.OpaqueID(attempt), 0, "")
		file := seam.RunArtifactFile{ArtifactID: seam.OpaqueID(artifact), Group: seam.RunArtifactEvidence, Kind: "log", LocationID: location, Path: path, DisplayPath: filepath.Base(path), State: state, ExitCode: exit, VersionID: seam.OpaqueID(source), Sources: []seam.RunArtifactSourceRef{ref}, Action: &seam.RunArtifactAction{Kind: "open", SourceID: seam.OpaqueID(source)}}
		out.Files = mergeFile(out.Files, file)
	}
	return rows.Err()
}

func mergeFile(files []seam.RunArtifactFile, item seam.RunArtifactFile) []seam.RunArtifactFile {
	for i := range files {
		if files[i].ArtifactID == item.ArtifactID {
			files[i].Sources = append(files[i].Sources, item.Sources...)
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
	return append(files, item)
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
