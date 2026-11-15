import type { RunArtifactIssue } from '../bridge/generated/review.gen';
import type { DAGJobsArtifactGroupKind } from './DAGJobsArtifacts';

/** The groups each host catalog source fills. A source the panel does not know is taken to feed every group. */
const sourceGroups: Readonly<Record<string, readonly DAGJobsArtifactGroupKind[]>> = {
  publications: ['uncommitted', 'committed', 'outside_repo'],
  review: ['uncommitted', 'committed'],
  dag_logs: ['evidence'],
  job_output: ['evidence'],
  transcripts: ['evidence'],
  open_actions: [],
};
const allGroups: readonly DAGJobsArtifactGroupKind[] = ['uncommitted', 'committed', 'outside_repo', 'evidence'];

const unreadSource: Readonly<Record<string, string>> = {
  publications: 'Files this run published could not be read.',
  review: 'Review changes for this run could not be read.',
  dag_logs: 'Exported transition logs could not be read.',
  job_output: 'Command outputs could not be read.',
  transcripts: 'Conversation transcripts could not be read.',
  open_actions: 'Earlier Open and Diff results could not be read.',
};

const leftOut: Readonly<Record<string, string>> = {
  current_state_unobserved: 'their state in your working tree could not be checked',
  commit_association_unobserved: 'their commit could not be confirmed',
  landing_receipt_unavailable: 'whether their review landed could not be read',
  repository_landing_unavailable: 'the commit that landed them could not be found',
};

/** The host's catalog issues as short lines: one per source it could not read and one per reason it left
 * files out, so a short or empty group is never taken for the run having produced nothing there. */
export function runArtifactIssueLines(issues: readonly RunArtifactIssue[]): readonly string[] {
  const lines = new Set<string>();
  for (const issue of issues) {
    if (issue.code === 'source_read_failed' && issue.source === 'transcripts') {
      lines.add(issue.identity ? `Transcript ${issue.identity} could not be exported. Any retained versions remain available; refresh after restoring access.` : 'Transcript inventory is not fully observed yet. Available retained versions may be stale; refresh to check again.');
      continue;
    }
    if (issue.code === 'source_read_failed') lines.add(unreadSource[issue.source] ?? 'Part of this run’s artifact list could not be read.');
    if (issue.code === 'legacy_exports_unverified') lines.add('Older transition logs may be missing because an earlier version kept only the newest 50.');
    if (issue.code === 'log_export_tail_incomplete') lines.add('A transition-log index record is incomplete. Retry Export transition log; if it still fails, preserve and restore the run’s .logexports file from a backup.');
  }
  for (const issue of issues) {
    if (issue.code !== 'source_read_failed' && issue.code !== 'legacy_exports_unverified' && issue.code !== 'log_export_tail_incomplete') lines.add(`Some files are not listed: ${leftOut[issue.code] ?? 'their state could not be checked'}.`);
  }
  return [...lines];
}

/** Groups whose rows may be short because a source that fills them was unread or left files out.
 * Such a group must not say it is empty of work; the host's own counts stay the authority where it sends them. */
export function runArtifactIncompleteGroups(issues: readonly RunArtifactIssue[]): readonly DAGJobsArtifactGroupKind[] {
  const groups = new Set<DAGJobsArtifactGroupKind>();
  for (const issue of issues) for (const kind of sourceGroups[issue.source] ?? allGroups) groups.add(kind);
  return [...groups];
}
