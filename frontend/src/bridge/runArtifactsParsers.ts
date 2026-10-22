import type { JobOutputCoverage } from './jobsWire';
import type { RunArtifactAction, RunArtifactFile, RunArtifactResource, RunArtifactSourceRef, RunArtifactsOpenCommand, RunArtifactsOpenReceipt, RunArtifactsQuery, RunArtifactsReply } from './runArtifactsWire';

const invalid = (): never => { throw new Error('The host returned an invalid run artifact observation.'); };
const object = (value: unknown): Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : invalid();
const text = (value: unknown): string => typeof value === 'string' && value.length > 0 ? value : invalid();
const integer = (value: unknown): number => typeof value === 'number' && Number.isSafeInteger(value) ? value : invalid();
const count = (value: unknown): number => integer(value) >= 0 ? value as number : invalid();
const bool = (value: unknown): boolean => typeof value === 'boolean' ? value : invalid();
const list = (value: unknown): readonly unknown[] => Array.isArray(value) ? value : invalid();
const date = (value: unknown): string => { const result = text(value); return Number.isFinite(Date.parse(result)) ? result : invalid(); };
const choice = <T extends string>(value: unknown, choices: readonly T[]): T => typeof value === 'string' && choices.includes(value as T) ? value as T : invalid();

export function parseRunArtifactSource(value: unknown): RunArtifactSourceRef {
  const row = object(value);
  return { source_id: text(row.source_id), source_kind: text(row.source_kind),
    ...(row.publication_id === undefined ? {} : { publication_id: text(row.publication_id) }),
    ...(row.task_id === undefined ? {} : { task_id: text(row.task_id) }),
    ...(row.attempt_id === undefined ? {} : { attempt_id: text(row.attempt_id) }),
    ...(row.revision === undefined ? {} : { revision: count(row.revision) }),
    ...(row.observed_at === undefined ? {} : { observed_at: date(row.observed_at) }) };
}

function action(value: unknown): RunArtifactAction {
  const row = object(value);
  const result: RunArtifactAction = { kind: choice(row.kind, ['open', 'diff']), source_id: text(row.source_id),
    ...(row.version_id === undefined ? {} : { version_id: text(row.version_id) }),
    ...(row.proposal_id === undefined ? {} : { proposal_id: text(row.proposal_id) }),
    ...(row.location_id === undefined ? {} : { location_id: text(row.location_id) }),
    ...(row.revision === undefined ? {} : { revision: count(row.revision) }),
    ...(row.digest === undefined ? {} : { digest: text(row.digest) }),
    ...(row.path === undefined ? {} : { path: text(row.path) }) };
  if (result.kind === 'diff' && (!result.proposal_id || !result.revision || !result.digest || !result.path)) invalid();
  return result;
}

function file(value: unknown): RunArtifactFile {
  const row = object(value);
  const result: RunArtifactFile = { artifact_id: text(row.artifact_id),
    group: choice(row.group, ['uncommitted', 'committed', 'outside', 'evidence']),
    kind: choice(row.kind, ['code', 'document', 'log']), location_id: text(row.location_id), path: text(row.path),
    ...(row.display_path === undefined ? {} : { display_path: text(row.display_path) }),
    state: choice(row.state, ['uncommitted', 'committed', 'outside_by_design', 'command_exit', 'retained', 'absent']),
    ...(row.repository === undefined ? {} : { repository: text(row.repository) }),
    ...(row.agent_name === undefined ? {} : { agent_name: text(row.agent_name) }),
    ...(row.short_commit === undefined ? {} : { short_commit: text(row.short_commit) }),
    ...(row.exit_code == null ? {} : { exit_code: integer(row.exit_code) }),
    ...(row.version_id === undefined ? {} : { version_id: text(row.version_id) }),
    ...(row.action == null ? {} : { action: action(row.action) }), sources: list(row.sources).map(parseRunArtifactSource) };
  if (result.state === 'committed' && !result.short_commit) invalid();
  if (result.state === 'command_exit' && result.exit_code === undefined) invalid();
  if (result.state === 'retained' && (result.group !== 'evidence' || result.short_commit !== undefined || result.exit_code !== undefined)) invalid();
  if (result.display_path !== undefined && result.group !== 'evidence') invalid();
  return result;
}

function coverage(value: unknown): JobOutputCoverage {
  const row = object(value);
  return { job_id: text(row.job_id), job_attempt_id: text(row.job_attempt_id), durable_through: count(row.durable_through),
    ...(row.observed_through == null ? {} : { observed_through: count(row.observed_through) }),
    retained_bytes: count(row.retained_bytes), dropped_bytes: count(row.dropped_bytes), reserved_bytes: count(row.reserved_bytes),
    reserved_chunks: count(row.reserved_chunks), closed: bool(row.closed), drain_complete: bool(row.drain_complete),
    unknown_tail: bool(row.unknown_tail), loss_reasons: list(row.loss_reasons).map(text) };
}

function resource(value: unknown): RunArtifactResource {
  const row = object(value);
  return { resource_id: text(row.resource_id), kind: text(row.kind), label: text(row.label),
    ...(row.coverage == null ? {} : { coverage: coverage(row.coverage) }), sources: list(row.sources).map(parseRunArtifactSource) };
}

export function parseRunArtifactsReply(value: unknown, query: RunArtifactsQuery): RunArtifactsReply {
  const row = object(value);
  const result: RunArtifactsReply = { run_id: text(row.run_id), snapshot_id: text(row.snapshot_id),
    catalog_revision: count(row.catalog_revision), observed_at: date(row.observed_at),
    ...(row.file_count == null ? {} : { file_count: count(row.file_count) }),
    ...(row.uncommitted_count == null ? {} : { uncommitted_count: count(row.uncommitted_count) }),
    ...(row.resource_count == null ? {} : { resource_count: count(row.resource_count) }),
    ...(row.source_set_id === undefined ? {} : { source_set_id: text(row.source_set_id) }),
    ...(row.source_set_digest === undefined ? {} : { source_set_digest: text(row.source_set_digest) }),
    files: list(row.files).map(file), resources: list(row.resources).map(resource), open_receipts: list(row.open_receipts).map((value) => parseRunArtifactsOpenReceipt(value)),
    issues: list(row.issues).map((value) => { const issue = object(value); return { source: text(issue.source), code: text(issue.code), ...(issue.identity === undefined ? {} : { identity: text(issue.identity) }) }; }),
    has_more: bool(row.has_more), ...(row.next_cursor === undefined ? {} : { next_cursor: text(row.next_cursor) }) };
  if (result.run_id !== query.run_id || (query.snapshot_id !== undefined && result.snapshot_id !== query.snapshot_id)) invalid();
  if (result.open_receipts.some((receipt) => receipt.run_id !== result.run_id)) invalid();
  if (result.has_more && (!result.next_cursor || !/^[1-9][0-9]*$/.test(result.next_cursor) || !Number.isSafeInteger(Number(result.next_cursor)))) invalid();
  return result;
}

export function parseRunArtifactsOpenReceipt(value: unknown, command?: RunArtifactsOpenCommand): RunArtifactsOpenReceipt {
  const row = object(value);
  const result: RunArtifactsOpenReceipt = { command_id: text(row.command_id), run_id: text(row.run_id),
    artifact_id: text(row.artifact_id), source_id: text(row.source_id), effect: choice(row.effect, ['', 'editor_launched', 'review_diff_loaded', 'external_effect_unconfirmed']), state: choice(row.state, ['launched', 'loaded', 'failed', 'uncertain']),
    ...(row.location_id === undefined ? {} : { location_id: text(row.location_id) }),
    ...(row.proposal_id === undefined ? {} : { proposal_id: text(row.proposal_id) }),
    ...(row.revision === undefined ? {} : { revision: count(row.revision) }),
    ...(row.digest === undefined ? {} : { digest: text(row.digest) }),
    ...(row.path === undefined ? {} : { path: text(row.path) }),
    ...(row.error_code === undefined ? {} : { error_code: text(row.error_code) }) };
  const replayed = row.replayed === undefined ? undefined : bool(row.replayed);
  if (command && (result.command_id !== command.command_id || result.run_id !== command.run_id || result.artifact_id !== command.artifact_id || result.source_id !== command.source_id || result.location_id !== command.location_id)) invalid();
  if (result.state === 'loaded' && (result.effect !== 'review_diff_loaded' || (command && command.action !== 'diff') || !result.proposal_id || !result.revision || !result.digest || !result.path)) invalid();
  if (result.state === 'launched' && (result.effect !== 'editor_launched' || (command && command.action !== 'open'))) invalid();
  if (result.state === 'failed' && result.effect !== '') invalid();
  if (result.state === 'uncertain' && result.effect !== 'external_effect_unconfirmed') invalid();
  return { ...result, ...(replayed === undefined ? {} : { replayed }) };
}
