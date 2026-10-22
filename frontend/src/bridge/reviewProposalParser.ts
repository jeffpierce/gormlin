import { parseRunArtifactSource } from './runArtifactsParsers';
import type { RunReviewSetRef, RunReviewSourceReference, RunSetReviewOrigin, WorkerReviewOrigin } from './runReviewWire';
import type { ReviewFile, ReviewProposal } from './reviewWire';

const invalid = (): never => { throw new Error('The host returned an invalid changeset review observation.'); };
const object = (value: unknown): Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : invalid();
const text = (value: unknown, empty = false): string => typeof value === 'string' && (empty || value.length > 0) ? value : invalid();
const count = (value: unknown): number => typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : invalid();
const bool = (value: unknown): boolean => typeof value === 'boolean' ? value : invalid();
const list = (value: unknown, maximum?: number): readonly unknown[] => Array.isArray(value) && (maximum === undefined || value.length <= maximum) ? value : invalid();
const date = (value: unknown): string => { const result = text(value); return Number.isFinite(Date.parse(result)) ? result : invalid(); };
const choice = <T extends string>(value: unknown, values: readonly T[]): T => typeof value === 'string' && values.includes(value as T) ? value as T : invalid();

export function parseRunReviewSetRef(value: unknown): RunReviewSetRef {
  const row = object(value);
  return { run_id: text(row.run_id), snapshot_id: text(row.snapshot_id), source_set_id: text(row.source_set_id), catalog_revision: count(row.catalog_revision), digest: text(row.digest) };
}

function source(value: unknown): RunReviewSourceReference {
  const row = object(value);
  return { ...parseRunArtifactSource(row), digest: text(row.digest) };
}

export function parseReviewFile(value: unknown, aggregate = false): ReviewFile {
  const row = object(value);
  return { path: text(row.path), disposition: choice(row.disposition, aggregate ? ['added', 'modified', 'deleted', 'unchanged'] : ['added', 'modified', 'deleted']),
    before_sha256: text(row.before_sha256, true), after_sha256: text(row.after_sha256, true), before_mode: text(row.before_mode, true), after_mode: text(row.after_mode, true),
    binary: bool(row.binary), added: count(row.added), removed: count(row.removed),
    ...(row.sources === undefined ? {} : { sources: list(row.sources).map(source) }) };
}

function runOrigin(value: unknown): RunSetReviewOrigin {
  const row = object(value), operator = object(row.operator), parent = object(row.parent);
  const endpointGeneration = count(operator.endpoint_generation);
  if (endpointGeneration < 1) invalid();
  return { kind: 'run_review_set', run_review_set: {
    operator: { endpoint_id: text(operator.endpoint_id), endpoint_generation: endpointGeneration, principal_id: text(operator.principal_id), host_id: text(operator.host_id) },
    parent: { conversation_id: text(parent.conversation_id), standing_agent_id: text(parent.standing_agent_id), head_id: text(parent.head_id), generation: count(parent.generation) },
    source_set: parseRunReviewSetRef(row.source_set), captured_at: date(row.captured_at) } };
}

export function parseReviewProposal(value: unknown): ReviewProposal {
  const row = object(value), revision = count(row.revision);
  if (revision < 1) invalid();
  const common = { proposal_id: text(row.proposal_id), run_id: text(row.run_id),
    ...(row.supersedes_proposal_id === undefined ? {} : { supersedes_proposal_id: text(row.supersedes_proposal_id) }),
    intent: text(row.intent), state: choice(row.state, ['proposed', 'changes_requested', 'approved', 'landing', 'landed', 'partially_landed', 'failed', 'uncertain', 'revert_queued', 'reverting', 'reverted', 'partially_reverted', 'revert_uncertain']),
    revision, created_at: date(row.created_at), digest: text(row.digest) };
  const origin = row.origin === undefined ? undefined : object(row.origin);
  if (origin?.kind === 'run_review_set') {
    if (['task_id', 'attempt_id', 'standing_agent_id', 'repository', 'base_commit', 'files'].some((key) => row[key] !== undefined) || origin.worker_proposal !== undefined) invalid();
    const parsedOrigin = runOrigin(origin.run_review_set);
    if (parsedOrigin.run_review_set.source_set.run_id !== common.run_id) invalid();
    const locations = new Set<string>();
    const captures = list(row.repository_captures).map((value) => {
      const capture = object(value), locationId = text(capture.location_id), files = list(capture.files).map((value) => parseReviewFile(value, true));
      if (locations.has(locationId) || !files.length || files.some((file) => !file.sources?.length) || new Set(files.map((file) => file.path)).size !== files.length) invalid();
      locations.add(locationId);
      return { location_id: locationId, repository: text(capture.repository), base_commit: text(capture.base_commit, true), digest: text(capture.digest), files };
    });
    if (!captures.length) invalid();
    return { ...common, origin: parsedOrigin, repository_captures: captures };
  }
  if (origin && origin.kind !== 'worker_proposal') invalid();
  if (row.repository_captures !== undefined) invalid();
  const worker = { run_id: common.run_id, task_id: text(row.task_id), attempt_id: text(row.attempt_id), standing_agent_id: text(row.standing_agent_id) };
  let parsedOrigin: WorkerReviewOrigin | undefined;
  if (origin) {
    const coordinates = object(origin.worker_proposal);
    if (origin.run_review_set !== undefined || Object.entries(worker).some(([key, value]) => coordinates[key] !== value)) invalid();
    parsedOrigin = { kind: 'worker_proposal', worker_proposal: worker };
  }
  const files = list(row.files, 64).map((value) => parseReviewFile(value));
  if (!files.length) invalid();
  return { ...common, ...worker, ...(parsedOrigin ? { origin: parsedOrigin } : {}),
    ...(row.agent_display_name === undefined ? {} : { agent_display_name: text(row.agent_display_name) }),
    ...(row.task_title === undefined ? {} : { task_title: text(row.task_title) }),
    repository: text(row.repository), base_commit: text(row.base_commit), files };
}
