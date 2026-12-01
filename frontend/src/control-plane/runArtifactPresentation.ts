import type { RunArtifactFile } from '../bridge/generated/review.gen';
import type { RunReviewSetRef } from '../bridge/generated/review.gen';
import type { DAGJobsArtifactGroupKind, DAGJobsArtifactRow, DAGJobsArtifactsModel, DAGJobsArtifactState } from './DAGJobsArtifacts';
import type { RunArtifactsSnapshot } from './readRunArtifactsSnapshot';
import { runArtifactIncompleteGroups, runArtifactIssueLines } from './runArtifactIssues';

const groupOrder = ['uncommitted', 'committed', 'outside', 'evidence'] as const;
const groupKind = (kind: RunArtifactFile['group']): DAGJobsArtifactGroupKind => kind === 'outside' ? 'outside_repo' : kind;
function state(file: RunArtifactFile): DAGJobsArtifactState | undefined {
  switch (file.state) {
    case 'uncommitted': return { kind: 'uncommitted' };
    case 'committed': return file.short_commit ? { kind: 'committed', shortCommit: file.short_commit } : undefined;
    case 'outside_by_design': return { kind: 'outside_by_design' };
    case 'command_exit': return file.exit_code === undefined ? undefined : { kind: 'command_exit', exitCode: file.exit_code };
    case 'deleted': return { kind: 'deleted' };
    case 'absent': return undefined;
    case 'retained': return undefined;
  }
}

export function runReviewSet(snapshot: RunArtifactsSnapshot): RunReviewSetRef | undefined {
  return snapshot.source_set_id && snapshot.source_set_digest ? { run_id: snapshot.run_id, snapshot_id: snapshot.snapshot_id,
    source_set_id: snapshot.source_set_id, catalog_revision: snapshot.catalog_revision, digest: snapshot.source_set_digest } : undefined;
}

export function projectRunArtifacts(snapshot: RunArtifactsSnapshot): { readonly model: DAGJobsArtifactsModel; readonly rows: ReadonlyMap<string, RunArtifactFile> } {
  const rows = new Map<string, RunArtifactFile>();
  const model: DAGJobsArtifactsModel = { runId: snapshot.run_id, observedAt: snapshot.observed_at,
    ...(snapshot.file_count === undefined ? {} : { fileCount: snapshot.file_count }),
    ...(snapshot.uncommitted_count === undefined ? {} : { uncommittedCount: snapshot.uncommitted_count }),
    issues: runArtifactIssueLines(snapshot.issues), incompleteGroups: runArtifactIncompleteGroups(snapshot.issues),
    groups: groupOrder.map((kind) => ({ kind: groupKind(kind), rows: snapshot.files.filter((file) => file.group === kind).map((file): DAGJobsArtifactRow => {
      // Keep the logical DOM row stable across refreshes. Its handler closes over
      // this exact snapshot and explicit host action, never a later source list.
      const id = JSON.stringify([snapshot.run_id, file.group, file.location_id, file.artifact_id]);
      const observedState = state(file);
      rows.set(id, file);
      const agentAttributions = file.agent_attributions?.map((attribution) => ({
        ...attribution,
        sources: attribution.sources.map((source) => ({ ...source })),
      }));
      return { id, path: file.group === 'evidence' && file.display_path !== undefined ? file.display_path : file.path, ...(file.repository === undefined ? {} : { repository: file.repository }), kind: file.kind, ...(file.agent_name === undefined ? {} : { agentName: file.agent_name }),
        ...(agentAttributions === undefined ? {} : { agentAttributions }),
        ...(observedState === undefined ? {} : { state: observedState }), ...(file.action === undefined || file.state === 'deleted' ? {} : { action: file.action.kind }),
        ...(file.revert === undefined ? {} : { revert: true }) };
    }) })) };
  return { model, rows };
}
