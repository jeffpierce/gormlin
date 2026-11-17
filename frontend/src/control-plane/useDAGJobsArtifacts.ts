import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { RecoveryContext } from '../bridge/reconnectController';
import { createPushedReadController, ReadInvalidated, type PushedReadController, type ReadGuard } from '../bridge/stateTopic';
import { usePaneRecoveryReader } from '../shell/paneRecovery';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import type { RunArtifactsOpenCommand, RunArtifactsOpenReceipt } from '../bridge/generated/review.gen';
import type { ReviewActionReceipt, ReviewCommand, RunReviewCaptureCommand, RunReviewCaptureReply } from '../bridge/generated/review.gen';
import { ARTIFACT_READ_SUPERSEDED, readRunArtifactsSnapshot, type RunArtifactsSnapshot } from './readRunArtifactsSnapshot';
import { ARTIFACT_TOPICS, focusReadDue, observesWorkingTree, PUSHED_READ_GAP_MS, type ArtifactReadReason } from './runArtifactsReadPolicy';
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
  const live = useRef({ scope, runId, active, showing, qualified, onReviewProposal, client, epoch: 0, readGeneration: 0 });
  const previous = live.current;
  live.current = { scope, runId, active, showing, qualified, onReviewProposal, client,
    epoch: previous.epoch + (previous.scope !== scope || previous.active !== active || previous.client !== client ? 1 : 0),
    readGeneration: previous.readGeneration + (previous.scope !== scope || previous.showing !== showing ? 1 : 0) };
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const [stored, setStored] = useState<Observation>(() => empty(''));
  const reader = useRef<PushedReadController | null>(null);
  const nextReason = useRef<ArtifactReadReason>('opened');
  const requiredAuthorities = useRef(new Set<{ context: RecoveryContext }>());
  const lastTreeRead = useRef(0);
  const commandFlights = useRef(new Map<string, object>());
  const observation = stored.scope === scope ? stored : empty(scope);
  const patch = useCallback((captured: string, current: () => boolean, change: (previous: Observation) => Observation) => {
    if (!mounted.current || live.current.scope !== captured || !current()) return;
    setStored((previous) => !mounted.current || live.current.scope !== captured || !current() ? previous
      : change(previous.scope === captured ? previous : empty(captured)));
  }, []);

  /** One serialized read of the whole catalog; reads that observe the working tree say so to the host. */
  const readCatalog = useCallback(async (guard: ReadGuard) => {
    const { scope: capturedScope, epoch: capturedEpoch, client: currentClient, runId: currentRunId, readGeneration } = live.current;
    const reason = nextReason.current;
    nextReason.current = 'pushed';
    const lifetimeCurrent = () => mounted.current && live.current.active && live.current.client === currentClient
      && live.current.scope === capturedScope && live.current.epoch === capturedEpoch;
    const automatic = reason === 'opened' || reason === 'pushed' || reason === 'focus';
    const current = () => guard.isCurrent() && lifetimeCurrent() && live.current.readGeneration === readGeneration
      && (!automatic || live.current.showing);
    guard.check();
    if (!live.current.qualified || !lifetimeCurrent() || (automatic && !live.current.showing)) throw new ReadInvalidated();
    const tree = observesWorkingTree(reason);
    if (tree) lastTreeRead.current = Date.now();
    void currentClient.uiEvent({ level: 'debug', event: 'jobs.artifacts.read', surface: 'jobs', fields: { reader: 'dag.artifacts', run_id: currentRunId, reason, working_tree: tree, epoch: guard.epoch ?? 0 } }).catch(() => undefined);
    patch(capturedScope, current, (previous) => ({ ...previous, loading: true }));
    const request = readRunArtifactsSnapshot(currentClient, currentRunId, current, tree);
    try {
      const snapshot = await request;
      guard.check();
      if (current()) patch(capturedScope, current, (previous) => ({ ...previous, snapshot, error: '' }));
    } catch (cause) {
      if (cause === ARTIFACT_READ_SUPERSEDED) throw new ReadInvalidated();
      if (current()) patch(capturedScope, current, (previous) => ({ ...previous, error: adminErrorText(cause, 'The artifact observation is unavailable. Refresh to try again.') }));
      void currentClient.uiEvent({ level: 'warn', event: 'jobs.artifacts.read_failed', surface: 'jobs', fields: {
        reader: 'dag.artifacts', run_id: currentRunId, reason, epoch: guard.epoch ?? 0,
        cause: cause instanceof ReadInvalidated ? 'superseded' : 'required-read-failed',
      } }).catch(() => undefined);
      throw cause;
    } finally {
      if (current()) patch(capturedScope, current, (previous) => ({ ...previous, loading: false }));
    }
  }, [patch]);

  useLayoutEffect(() => {
    const controller = createPushedReadController(client, ARTIFACT_TOPICS, (guard) => {
      // Capture drain authority for this pass, including its deferred React setters.
      // Later ordinary passes must not inherit a finished pane-membership attempt.
      const authorities = [...requiredAuthorities.current];
      const isCurrent = () => guard.isCurrent()
        && authorities.every(({ context }) => !context.signal.aborted && context.isCurrent());
      return readCatalog({ ...guard, isCurrent,
        check() { if (!isCurrent()) throw new ReadInvalidated(); } });
    }, { minGapMs: PUSHED_READ_GAP_MS, initialRead: false, isCurrent: () => mounted.current && live.current.active
      && live.current.client === client && live.current.qualified
      && [...requiredAuthorities.current].every(({ context }) => !context.signal.aborted && context.isCurrent()) });
    reader.current = controller;
    return () => { if (reader.current === controller) reader.current = null; controller.dispose(); };
  }, [client, readCatalog]);

  useLayoutEffect(() => {
    const controller = reader.current;
    if (!controller) return;
    controller.invalidate();
    nextReason.current = 'pushed';
    if (qualified && active && showing) { nextReason.current = 'opened'; void controller.refresh().catch(() => undefined); }
  }, [active, client, qualified, scope, showing]);

  const refreshRequired = useCallback((context?: RecoveryContext) => {
    const controller = reader.current;
    if (!controller || !live.current.qualified || !live.current.active) return Promise.reject(new ReadInvalidated());
    if (context && (context.signal.aborted || !context.isCurrent())) return Promise.reject(new ReadInvalidated());
    nextReason.current = 'refresh';
    if (!context) return controller.refresh();
    // The controller retains connection context for future ordinary reads. Keep
    // the exact caller predicate separately for this entire required dirty drain;
    // each admitted pass captures it above so deferred effects remain fenced.
    // Match the shared controller's connection replacement boundary. Old passes
    // retain their captured authority, but cannot veto a new connection's drain.
    for (const authority of requiredAuthorities.current) {
      const old = authority.context;
      if (old.epoch !== context.epoch || old.hostIncarnation !== context.hostIncarnation || old.signal !== context.signal)
        requiredAuthorities.current.delete(authority);
    }
    const authority = { context };
    requiredAuthorities.current.add(authority);
    const connectionContext: RecoveryContext = { ...context, isCurrent: () => !context.signal.aborted };
    return controller.refresh(connectionContext).then(() => {
      if (context.signal.aborted || !context.isCurrent()) throw new ReadInvalidated();
    }).finally(() => { requiredAuthorities.current.delete(authority); });
  }, []);
  const refresh = useCallback(() => { void refreshRequired().catch(() => undefined); }, [refreshRequired]);
  const refreshVisible = useCallback((_epoch: number, context: RecoveryContext) => refreshRequired(context), [refreshRequired]);
  const invalidate = useCallback(() => {
    nextReason.current = 'pushed';
    reader.current?.invalidate();
  }, []);
  usePaneRecoveryReader({ id: 'dag.artifacts', refresh: refreshVisible, invalidate, visible: qualified && showing });

  useEffect(() => {
    if (!qualified || !showing) return;
    const current = () => mounted.current && live.current.scope === scope && live.current.showing && live.current.client === client;
    const onFocus = () => {
      if (document.visibilityState !== 'hidden' && current() && focusReadDue(live.current.showing, lastTreeRead.current, Date.now())) {
        nextReason.current = 'focus';
        void reader.current?.refresh().catch(() => undefined);
      }
    };
    window.addEventListener('focus', onFocus); document.addEventListener('visibilitychange', onFocus);
    return () => { window.removeEventListener('focus', onFocus); document.removeEventListener('visibilitychange', onFocus); };
  }, [client, qualified, refresh, scope, showing]);

  const reread = useCallback((reason: ArtifactReadReason) => {
    const controller = reader.current;
    if (!controller) return;
    nextReason.current = reason;
    void controller.refresh().catch(() => undefined);
  }, []);

  const snapshot = observation.snapshot;
  const presentation = useMemo(() => snapshot ? projectRunArtifacts(snapshot) : undefined, [snapshot]);
  // Only pending and failed commands are kept, one settled record per target; a success keeps nothing for its target.
  const saveCommand = (record: ArtifactCommandRecord) => patch(scope, () => mounted.current && live.current.scope === scope, (previous) => {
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
