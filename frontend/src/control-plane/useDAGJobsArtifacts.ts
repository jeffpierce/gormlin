import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import type { RunArtifactsOpenCommand, RunArtifactsOpenReceipt } from '../bridge/generated/review.gen';
import type { ReviewActionReceipt, ReviewCommand, RunReviewCaptureCommand, RunReviewCaptureReply } from '../bridge/generated/review.gen';
import { ARTIFACT_READ_SUPERSEDED, readRunArtifactsSnapshot, type RunArtifactsSnapshot } from './readRunArtifactsSnapshot';
import { ARTIFACT_TOPICS, focusReadDue, observesWorkingTree, PUSHED_READ_GAP_MS, type ArtifactReadReason } from './runArtifactsReadPolicy';
import { subscribePushedRead } from '../bridge/stateTopic';
import { projectRunArtifacts, runReviewSet } from './runArtifactPresentation';
import { controlPlaneError } from './useControlPlane';
import { adminErrorText } from '../admin/adminErrorText';

export type ArtifactCommandRecord = { readonly kind: 'open'; readonly command: RunArtifactsOpenCommand; readonly receipt?: RunArtifactsOpenReceipt; readonly pending: boolean; readonly error: string }
  | { readonly kind: 'capture'; readonly command: RunReviewCaptureCommand; readonly receipt?: RunReviewCaptureReply; readonly pending: boolean; readonly error: string }
  | { readonly kind: 'revert'; readonly command: ReviewCommand; readonly receipt?: ReviewActionReceipt; readonly pending: boolean; readonly error: string };
interface Observation {
  readonly scope: string; readonly snapshot?: RunArtifactsSnapshot; readonly loading: boolean; readonly error: string;
  readonly commands: readonly ArtifactCommandRecord[];
}
const empty = (scope: string): Observation => ({ scope, loading: false, error: '', commands: [] });
/** Commands with the same target: a newer command for it replaces the earlier settled one. */
const commandTarget = (record: ArtifactCommandRecord): string => record.kind === 'capture' ? 'capture'
  : record.kind === 'revert' ? `revert:${record.command.proposal_id}`
    : `open:${record.command.artifact_id}:${record.command.action}`;

/**
 * A run's artifact catalog and its commands. `active` is a surface that may run artifact commands (Jobs and
 * Board); `showing` is a surface with the catalog on screen (Jobs). Only a showing surface reads on its own:
 * once when it opens, once per pushed change marker, and on window focus. Board reads when Refresh is pressed.
 */
export function useDAGJobsArtifacts(client: HostClient, options: {
  readonly runId: string; readonly enabled: boolean; readonly active: boolean; readonly showing?: boolean;
  readonly onReviewProposal?: (id: string, target?: ReviewOpenTarget) => void;
}) {
  const { runId, enabled, active, onReviewProposal } = options;
  const showing = active && options.showing !== false;
  const qualified = enabled && Boolean(runId);
  const scope = JSON.stringify([qualified, runId]);
  const live = useRef({ scope, active, showing, onReviewProposal, epoch: 0 });
  live.current = { scope, active, showing, onReviewProposal, epoch: live.current.epoch + (live.current.scope !== scope || live.current.active !== active ? 1 : 0) };
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const [stored, setStored] = useState<Observation>(() => empty(''));
  const [refreshId, setRefreshId] = useState(0);
  const nextReason = useRef<ArtifactReadReason>('opened');
  const handledRefresh = useRef(0);
  const lastTreeRead = useRef(0);
  const queryFlight = useRef<Promise<void> | null>(null);
  const commandFlights = useRef(new Map<string, object>());
  const observation = stored.scope === scope ? stored : empty(scope);
  const patch = useCallback((captured: string, change: (previous: Observation) => Observation) => {
    if (!mounted.current || live.current.scope !== captured) return;
    setStored((previous) => change(previous.scope === captured ? previous : empty(captured)));
  }, []);
  const reread = useCallback((reason: ArtifactReadReason) => { nextReason.current = reason; setRefreshId((value) => value + 1); }, []);
  const refresh = useCallback(() => reread('refresh'), [reread]);

  /** One serialized read of the whole catalog; reads that observe the working tree say so to the host. */
  const readCatalog = useCallback(async (reason: ArtifactReadReason, current: () => boolean) => {
    while (queryFlight.current) await queryFlight.current;
    if (!current()) return;
    const tree = observesWorkingTree(reason);
    if (tree) lastTreeRead.current = Date.now();
    void client.uiEvent({ level: 'debug', event: 'jobs.artifacts.read', surface: 'jobs', fields: { run_id: runId, reason, working_tree: tree } }).catch(() => undefined);
    patch(scope, (previous) => ({ ...previous, loading: true }));
    const request = readRunArtifactsSnapshot(client, runId, current, tree);
    const flight = request.then(() => undefined, () => undefined);
    queryFlight.current = flight;
    try {
      const snapshot = await request;
      if (current()) patch(scope, (previous) => ({ ...previous, snapshot, error: '' }));
    } catch (cause) {
      // Retain a prior snapshot but make every read failure visible, including
      // typed bridge failures which are plain objects rather than Errors.
      if (cause !== ARTIFACT_READ_SUPERSEDED && current()) patch(scope, (previous) => ({ ...previous, error: adminErrorText(cause, 'The artifact observation is unavailable. Refresh to try again.') }));
    } finally {
      if (queryFlight.current === flight) queryFlight.current = null;
      if (current()) patch(scope, (previous) => ({ ...previous, loading: false }));
    }
  }, [client, patch, runId, scope]);

  useEffect(() => {
    if (!qualified || !showing) return;
    // The host pushes a change marker when anything the catalog shows moves (ARTIFACT_TOPICS); the working
    // tree publishes none, so opening, Refresh, a command and a window focus ask the host to observe it.
    let alive = true; let first = true;
    handledRefresh.current = refreshId;
    const opening = nextReason.current; nextReason.current = 'opened';
    const current = () => alive && live.current.scope === scope && live.current.showing;
    const stop = subscribePushedRead(client, ARTIFACT_TOPICS, async () => {
      const reason: ArtifactReadReason = first ? opening : 'pushed'; first = false;
      await readCatalog(reason, current);
    }, { minGapMs: PUSHED_READ_GAP_MS });
    const onFocus = () => {
      if (document.visibilityState !== 'hidden' && focusReadDue(live.current.showing, lastTreeRead.current, Date.now())) void readCatalog('focus', current);
    };
    window.addEventListener('focus', onFocus); document.addEventListener('visibilitychange', onFocus);
    return () => { alive = false; stop(); window.removeEventListener('focus', onFocus); document.removeEventListener('visibilitychange', onFocus); };
  }, [client, qualified, readCatalog, refreshId, scope, showing]);

  useEffect(() => {
    // A surface that does not show the catalog reads it only when asked (Board's Refresh, a retried command).
    if (!qualified || !active || showing || refreshId === handledRefresh.current) return;
    handledRefresh.current = refreshId;
    const reason = nextReason.current; nextReason.current = 'opened';
    let alive = true;
    void readCatalog(reason, () => alive && live.current.scope === scope && live.current.active);
    return () => { alive = false; };
  }, [active, qualified, readCatalog, refreshId, scope, showing]);

  const snapshot = observation.snapshot;
  const presentation = useMemo(() => snapshot ? projectRunArtifacts(snapshot) : undefined, [snapshot]);
  // Only pending and failed commands are kept, one settled record per target; a success keeps nothing for its target.
  const saveCommand = (record: ArtifactCommandRecord) => patch(scope, (previous) => {
    const others = previous.commands.filter((item) => item.command.command_id !== record.command.command_id
      && !(!item.pending && commandTarget(item) === commandTarget(record)));
    return { ...previous, commands: record.receipt !== undefined && !record.error ? others : [...others, record] };
  });
  const execute = async (record: ArtifactCommandRecord) => {
    if (!mounted.current || !qualified || live.current.scope !== scope || !live.current.active || commandFlights.current.has(record.command.command_id)) return;
    const epoch = live.current.epoch;
    const token = {}; commandFlights.current.set(record.command.command_id, token);
    saveCommand({ ...record, pending: true, error: '' });
    try {
      if (record.kind === 'open') {
        const receipt = await client.openRunArtifact(record.command);
        saveCommand({ ...record, pending: false, error: receipt.state === 'failed' || receipt.state === 'interrupted'
          ? [receipt.error_message || receipt.error_code || 'The artifact action failed.', receipt.error_remedy].filter(Boolean).join(' ') : '', receipt });
        if (mounted.current && live.current.scope === scope && live.current.epoch === epoch && live.current.active && receipt.effect === 'review_diff_loaded' && receipt.state === 'loaded') {
          live.current.onReviewProposal?.(receipt.proposal_id!, { path: receipt.path, location_id: receipt.location_id, digest: receipt.digest, revision: receipt.revision });
        }
      } else if (record.kind === 'revert') {
        // The review host admits the revert of this exact landed change; its progress shows in the change's review.
        const receipt = await client.reviewCommand(record.command);
        const failed = receipt.state === 'failed' || receipt.state === 'interrupted';
        saveCommand({ ...record, pending: false, error: failed ? receipt.error || 'The revert was not queued.' : '', receipt });
        console.info('jobs.artifact.revert', { run_id: runId, proposal_id: record.command.proposal_id, command_id: record.command.command_id, state: receipt.state });
        if (!failed && mounted.current && live.current.scope === scope && live.current.epoch === epoch && live.current.active) live.current.onReviewProposal?.(receipt.proposal_id);
      } else {
        const receipt = await client.captureRunReview(record.command);
        saveCommand({ ...record, pending: false, error: '', receipt });
        if (mounted.current && live.current.scope === scope && live.current.epoch === epoch && live.current.active) live.current.onReviewProposal?.(receipt.proposal.proposal_id, { digest: receipt.proposal.digest, revision: receipt.proposal.revision });
      }
      if (mounted.current && live.current.scope === scope) reread('command');
    } catch (cause) { saveCommand({ ...record, pending: false, error: controlPlaneError(cause) }); }
    finally { if (commandFlights.current.get(record.command.command_id) === token) commandFlights.current.delete(record.command.command_id); }
  };
  const open = (rowId: string, action: 'diff' | 'open') => {
    const file = presentation?.rows.get(rowId), target = file?.action;
    if (!snapshot || !file || !target || target.kind !== action) return;
    if (action === 'diff' && !onReviewProposal) return;
    const command: RunArtifactsOpenCommand = { command_id: crypto.randomUUID(), run_id: runId, snapshot_id: snapshot.snapshot_id,
      artifact_id: file.artifact_id, source_id: target.source_id, action: target.kind,
      ...(target.version_id === undefined ? {} : { version_id: target.version_id }), ...(target.location_id === undefined ? {} : { location_id: target.location_id }) };
    void execute({ kind: 'open', command, pending: false, error: '' });
  };
  const revert = (rowId: string) => {
    const target = presentation?.rows.get(rowId)?.revert;
    if (!target) return;
    const command: ReviewCommand = { command_id: crypto.randomUUID(), proposal_id: target.proposal_id, revision: target.revision, digest: target.digest, action: 'revert' };
    void execute({ kind: 'revert', command, pending: false, error: '' });
  };
  const reverting = (rowId: string): boolean => {
    const target = presentation?.rows.get(rowId)?.revert;
    return target !== undefined && observation.commands.some((record) => record.kind === 'revert' && record.pending && record.command.proposal_id === target.proposal_id);
  };
  const sourceSet = snapshot ? runReviewSet(snapshot) : undefined;
  const canReviewAll = qualified && active && !observation.error && Boolean(onReviewProposal && sourceSet) && snapshot?.uncommitted_count !== 0;
  // The host offers a run review set only for run work still uncommitted in the
  // working tree; the disabled control says which condition withheld it.
  const reviewAllUnavailable = canReviewAll ? '' : !qualified || !active || !onReviewProposal ? 'Run review is not available on this surface.'
    : observation.error ? 'Refresh the failed artifact read before reviewing this run.'
    : !snapshot ? 'Reading this run\u2019s artifact inventory.'
      : snapshot.uncommitted_count === undefined ? 'This run\u2019s working-tree inventory is incomplete, so no set was offered to review as one change.'
        : snapshot.uncommitted_count === 0 ? 'Nothing from this run is uncommitted in your working tree, so there is no set to review as one change. Task changesets are reviewed in Board \u203a What changes.'
          : 'The host offered no review set for this artifact snapshot.';
  const capture = observation.commands.filter((record) => record.kind === 'capture').pop();
  const reviewAll = () => {
    if (!canReviewAll || !sourceSet) return;
    void execute({ kind: 'capture', command: { command_id: crypto.randomUUID(), source_set: sourceSet }, pending: false, error: '' });
  };
  return { ...observation, model: presentation?.model, canReviewAll, reviewAll, reviewAllUnavailable,
    reviewAllPending: capture?.pending === true, reviewAllError: capture?.error ?? '',
    onDiff: onReviewProposal && !observation.error ? (id: string) => open(id, 'diff') : undefined, onOpen: !observation.error ? (id: string) => open(id, 'open') : undefined,
    onRevert: !observation.error ? revert : undefined, reverting,
    /** Opens one change in the Board's review pane, as Review this change does; absent where this surface has no review pane. */
    reviewProposal: onReviewProposal ? (proposalId: string) => onReviewProposal(proposalId) : undefined,
    refresh, retry: (record: ArtifactCommandRecord) => void execute(record) };
}
export type DAGJobsArtifactsController = ReturnType<typeof useDAGJobsArtifacts>;
