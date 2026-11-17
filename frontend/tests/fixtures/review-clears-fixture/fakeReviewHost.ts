import type { HostClient } from '../../../src/bridge/client';
import type { ReviewActionReceipt, ReviewCommand, ReviewFile, ReviewFileDiff, ReviewProposal, ReviewProposalState, ReviewQuery, ReviewReply } from '../../../src/bridge/generated/review.gen';
import type { UIEventInput } from '../../../src/bridge/uiEventClient';

export const FIXTURE_RUN = 'run-fixture-0001';
const LANDING_MS = 700, LANDED_MS = 2200;

interface Row { proposal: ReviewProposal; readonly diffs: ReadonlyMap<string, ReviewFileDiff>; actions: ReviewActionReceipt[] }
export interface FakeReviewHost {
  readonly client: HostClient;
  readonly reset: () => void;
  readonly addProposal: () => void;
  readonly states: () => string;
}

const hex = (seed: number) => (seed * 2654435761 >>> 0).toString(16).padStart(8, '0');
/** The host's needs_person for an owner below Full access: a decision or a recovery is the person's. */
const needsPerson = (state: ReviewProposalState) => ['proposed', 'failed', 'interrupted', 'partially_landed', 'partially_reverted', 'revert_interrupted'].includes(state);
function fileOf(path: string, lines: readonly string[]): { readonly file: ReviewFile; readonly diff: ReviewFileDiff } {
  const file: ReviewFile = { path, disposition: 'added', before_sha256: '', after_sha256: hex(path.length * 31), before_mode: '', after_mode: '100644', binary: false, added: lines.length, removed: 0 };
  const diff: ReviewFileDiff = { path, binary: false, added: lines.length, removed: 0,
    lines: [{ kind: 'hunk', text: `@@ -0,0 +1,${lines.length} @@` }, ...lines.map((text, index) => ({ kind: 'added' as const, text, new_line: index + 1 }))] };
  return { file, diff };
}
function rowOf(seed: number, intent: string, task: string, files: readonly (readonly [string, readonly string[]])[]): Row {
  const built = files.map(([path, lines]) => fileOf(path, lines));
  const proposal: ReviewProposal = { proposal_id: `proposal-${hex(seed)}`, run_id: FIXTURE_RUN, task_id: `task-${hex(seed + 1)}`, attempt_id: `attempt-${hex(seed + 2)}`,
    standing_agent_id: 'agent:worker:fixture', agent_display_name: 'Fixture worker', task_title: task, intent, state: 'proposed', needs_person: true, revision: 1,
    created_at: new Date(Date.UTC(2026, 10, 15, 12, seed)).toISOString(), repository: 'C:/work/fixture-repo', base_commit: hex(seed + 3), digest: `digest-${hex(seed + 4)}`,
    files: built.map((item) => item.file) };
  return { proposal, diffs: new Map(built.map((item) => [item.file.path, item.diff])), actions: [] };
}
const initialRows = (): Row[] => [
  rowOf(1, 'Docs site: read-only MVP', 'Build the docs site', [
    ['site/index.html', ['<!doctype html>', '<title>Docs</title>', '<main id="docs"></main>']],
    ['site/docs.css', ['main { max-width: 72ch; margin: auto; }']],
    ['site/README.md', ['# Docs site', 'Read-only for now.']]]),
  rowOf(2, 'Board: list the run\'s changes', 'Show changes on the Board', [
    ['board/changes.ts', ['export const changes = [];', 'export function list() { return changes; }']],
    ['board/changes.css', ['.changes { display: grid; gap: 8px; }']]]),
];

/**
 * The review side of a host in memory: one run, its changes, and the landing
 * and revert steps a real host takes, on a timer. Reads are silent; every
 * command, state step and app report goes to the log.
 */
export function createFakeReviewHost(log: (line: string) => void, failNextLanding: () => boolean): FakeReviewHost {
  let rows = initialRows();
  let added = 2;
  let generation = 0;
  // The host's review push (gormlin.state.changed.v1, topic review, scope the run) after each write of the run's rows.
  const listeners = new Set<(event: { schema_version: string; correlation_id: string; payload: Record<string, unknown> }) => void>();
  let pushes = 0;
  const pushReview = () => { pushes += 1; const event = { schema_version: 'gormlin.state.changed.v1', correlation_id: `fixture-push-${pushes}`, payload: { topic: 'review', scope: FIXTURE_RUN, revision: 0, sequence: pushes } }; setTimeout(() => listeners.forEach((fn) => fn(event)), 0); };
  const subscribeEvents = (fn: (event: { schema_version: string; correlation_id: string; payload: Record<string, unknown> }) => void) => { listeners.add(fn); return () => { listeners.delete(fn); }; };
  const find = (id: string) => rows.find((row) => row.proposal.proposal_id === id);
  const step = (row: Row, state: ReviewProposalState, gen: number, note = '') => {
    if (gen !== generation) return;
    row.proposal = { ...row.proposal, state, needs_person: needsPerson(state) };
    log(`host  "${row.proposal.intent}" is now ${state}${note}`);
    pushReview();
  };
  const receipt = (command: ReviewCommand, row: Row, state: ReviewActionReceipt['state'], extra: Partial<ReviewActionReceipt> = {}): ReviewActionReceipt => {
    const out: ReviewActionReceipt = { task_id: row.proposal.task_id ?? 'task', command_id: command.command_id, proposal_id: command.proposal_id, action: command.action, state, ...extra };
    row.actions = [out, ...row.actions.filter((item) => item.command_id !== command.command_id)].slice(0, 20);
    pushReview();
    return out;
  };
  const refuse = (message: string): never => { log(`host  refused: ${message}`); throw Object.assign(new Error(message), { code: 'ERR-REVIEW-STATE' }); };

  const reviewQuery = async (query: ReviewQuery): Promise<ReviewReply> => {
    if (query.action === 'list') {
      if (query.run_id !== FIXTURE_RUN) return { proposals: [], has_more: false };
      return { proposals: rows.slice().reverse().map((row) => row.proposal), has_more: false };
    }
    const row = find(query.proposal_id ?? '');
    if (!row) throw new Error('No such change in this fixture.');
    if (query.action === 'file') { const diff = row.diffs.get(query.path ?? ''); if (!diff) throw new Error('No such file in this change.'); return { proposal: row.proposal, diff, has_more: false }; }
    if (query.action === 'recovery') return { proposal: row.proposal, recovery: { state: 'not_applied', reason: 'Nothing was applied; the repository is as it was before the approval.' }, has_more: false };
    return { proposal: row.proposal, actions: row.actions, has_more: false };
  };

  const reviewCommand = async (command: ReviewCommand): Promise<ReviewActionReceipt> => {
    const row = find(command.proposal_id);
    if (!row) return refuse('the change is not in this run');
    const { state, intent } = row.proposal;
    log(`host  ${command.action} received for "${intent}" (state ${state})`);
    const gen = generation;
    switch (command.action) {
      case 'approve': {
        if (state !== 'proposed') return refuse(`approve needs a proposed change, this one is ${state}`);
        const fails = failNextLanding();
        step(row, 'approved', gen);
        setTimeout(() => step(row, 'landing', gen), LANDING_MS);
        setTimeout(() => {
          if (fails) { step(row, 'failed', gen, ' (the fixture was told to fail this landing)'); receipt(command, row, 'failed', { error: 'The landing stopped before the commit was written.' }); return; }
          const commit = hex(Date.now() & 0xffff) + hex(7);
          step(row, 'landed', gen, ` at commit ${commit.slice(0, 8)}`); receipt(command, row, 'completed', { commit });
        }, LANDED_MS);
        return receipt(command, row, 'queued');
      }
      case 'reject':
        if (state !== 'proposed') return refuse(`reject needs a proposed change, this one is ${state}`);
        step(row, 'rejected', gen); return receipt(command, row, 'rejected');
      case 'request_changes':
        if (state !== 'proposed') return refuse(`request changes needs a proposed change, this one is ${state}`);
        step(row, 'changes_requested', gen); return receipt(command, row, 'queued');
      case 'revert': {
        if (state !== 'landed') return refuse(`revert needs a landed change, this one is ${state}`);
        step(row, 'revert_queued', gen);
        setTimeout(() => step(row, 'reverting', gen), LANDING_MS);
        setTimeout(() => { const commit = hex((Date.now() + 5) & 0xffff) + hex(9); step(row, 'reverted', gen, ` by inverse commit ${commit.slice(0, 8)}`); receipt(command, row, 'completed', { commit }); }, LANDED_MS);
        return receipt(command, row, 'queued');
      }
      case 'cancel_landing':
        if (state !== 'approved') return receipt(command, row, 'failed', { error: 'The landing had already started; it was not cancelled.' });
        step(row, 'proposed', gen); return receipt(command, row, 'cancelled');
      case 'open_editor':
        log(`host  (no editor here) would open ${command.path ?? ''}`); return receipt(command, row, 'launched');
      default:
        return refuse(`${command.action} is not part of this fixture`);
    }
  };

  const uiEvent = async (event: UIEventInput) => { log(`app   ${event.level} ${event.event} ${JSON.stringify(event.fields ?? {})}`); return {}; };
  const exportDAGLog = async () => { throw new Error('This fixture has no transition log.'); };
  const client = { reviewQuery, reviewCommand, uiEvent, exportDAGLog, subscribeEvents } as unknown as HostClient;
  return {
    client,
    reset: () => { generation += 1; rows = initialRows(); added = 2; log('host  run reset: two proposed changes'); pushReview(); },
    addProposal: () => { added += 1; const row = rowOf(added + 10, `Extra change ${added - 1}`, 'A later task', [[`extra/change-${added}.txt`, [`change ${added}`]]]); rows.push(row); log(`host  new proposed change "${row.proposal.intent}"`); pushReview(); },
    states: () => rows.slice().reverse().map((row) => `${row.proposal.intent}: ${row.proposal.state}`).join(' · '),
  };
}
