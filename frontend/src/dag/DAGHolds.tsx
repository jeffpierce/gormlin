import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useRef, useState } from 'react';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { ReactNode } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGHoldAction, DAGHoldMutation, DAGHoldRulingCommand, DAGHoldSnapshot, DAGSnapshot } from '../bridge/generated/dag.gen';
import type { HoldTarget } from '../control-plane/useControlPlane';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { Badge } from '../primitives/badge';
import { stateFor } from '../state-vocab';
import { HoldCard, isActiveHold } from './HoldCard';
import type { GlobalRulingObservation } from './rulingInboxObservation';
import './dag.css';
import { adminErrorText } from '../admin/adminErrorText';
import { useDisclosureOpen } from './useDisclosureOpen';
import { useNow } from '../control-plane/useNow';

type Retained = { readonly command: DAGHoldRulingCommand; readonly hold: DAGHoldSnapshot };
const definitiveCodes = new Set(['ERR-DAG-CONFLICT', 'ERR-DAG-INVALID', 'ERR-DAG-HELD', 'ERR-GENERATION-STALE', 'ERR-CATALOG-STALE', 'ERR-CONFIG-STALE', 'ERR-CONFIG-INVALID']);
const errorText = (error: unknown): string => adminErrorText(error, 'The job hold host reply was unavailable.');
const isUnanswered = (error: unknown): boolean => {
  if (typeof error !== 'object' || error === null || Array.isArray(error)) return true;
  const code = (error as Record<string, unknown>).code;
  return typeof code !== 'string' || !definitiveCodes.has(code);
};
const bytes = (value: string): number => typeof TextEncoder === 'undefined' ? value.length : new TextEncoder().encode(value).length;
export interface DAGHoldView {
  readonly after?: number;
  readonly includeSettled: boolean;
  readonly onChange: (query: { after?: number; includeSettled: boolean }) => void;
}
export interface DAGHoldsProps {
  readonly client: HostClient;
  readonly runId?: string;
  readonly projection?: DAGSnapshot | null;
  readonly onRefreshProjection?: () => void;
  readonly projectionLoading?: boolean;
  readonly projectionError?: string | null;
  readonly initiallyExpanded?: boolean;
  readonly holdView?: DAGHoldView;
  readonly active?: boolean;
  readonly focusTaskId?: string;
  readonly focusAttemptId?: string | null;
  readonly focusHold?: HoldTarget | null;
  readonly rulingInbox?: ReactNode;
  readonly globalRulings?: GlobalRulingObservation;
  readonly policyParkCount?: number;
  readonly policyParkComplete?: boolean;
  readonly policyParkLoading?: boolean;
  readonly policyParkError?: string | null;
  readonly policyParkAttention?: boolean;
  readonly policyParkFocusId?: string;
  /** Held runs with no worker question; the ruling inbox shows a card for each, so they keep it visible. */
  readonly stuckRunCount?: number;
  /** Held by the caller, the disclosure is shown as it was left when its surface is opened again. */
  readonly open?: boolean;
  readonly onOpenChange?: (open: boolean) => void;
  /** Shows a hold's run, for the hold menu, where the surface can. */
  readonly onShowRun?: (runId: string) => void;
  /** Opens a hold's worker conversation, for the hold menu, where the surface can. */
  readonly onOpenConversation?: (conversationId: string) => Promise<void>;
}

export function DAGHolds({ client, runId, projection, onRefreshProjection, projectionLoading = false, projectionError = null, initiallyExpanded = false, holdView, active = true, focusTaskId, focusAttemptId, focusHold, rulingInbox, globalRulings, policyParkCount, policyParkComplete = false, policyParkLoading = false, policyParkError, policyParkAttention = false, policyParkFocusId, stuckRunCount = 0, open, onOpenChange, onShowRun, onOpenConversation }: DAGHoldsProps) {
  const external = projection !== undefined;
  const inbox = rulingInbox !== undefined && rulingInbox !== null; // only the Board's ruling inbox passes one
  const [expanded, setExpanded] = useDisclosureOpen(client, inbox ? 'ruling_inbox' : 'holds', inbox ? 'board' : 'admin', initiallyExpanded, open, onOpenChange); const [localSnapshot, setSnapshot] = useState<DAGSnapshot | null>(null);
  const snapshot = external ? projection : localSnapshot;
  // A section that owns its read (Admin's) watches the host while collapsed too, so its chip says what the Board says.
  const watching = expanded || !external;
  const globalHolds = globalRulings?.observedHolds ?? [];
  const holdKey = (hold: DAGHoldSnapshot) => `${hold.run_id}:${hold.task_id}:${hold.attempt_id}:${hold.hold_id}:${hold.generation}`;
  const globalHoldKeys = new Set(globalHolds.map(holdKey));
  const displayHolds = [...globalHolds, ...(snapshot?.holds ?? []).filter((hold) => !globalHoldKeys.has(holdKey(hold)))];
  // How long the oldest open hold has waited, read from its creation time and ticking while any hold is open and the surface is on screen.
  const oldestOpenAt = displayHolds.filter(isActiveHold).reduce<number | undefined>((oldest, hold) => { const at = Date.parse(hold.created_at); return Number.isFinite(at) ? Math.min(oldest ?? at, at) : oldest; }, undefined);
  const heldNow = useNow(active && oldestOpenAt !== undefined);
  const heldText = oldestOpenAt === undefined ? undefined : (() => { const seconds = Math.max(0, Math.floor((heldNow - oldestOpenAt) / 1000)); return `held ${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`; })();
  const exactTargetHold = focusHold === null || focusHold === undefined ? undefined : displayHolds.find((hold) => hold.run_id === focusHold.runId && hold.task_id === focusHold.taskId && hold.attempt_id === focusHold.attemptId && hold.hold_id === focusHold.holdId);
  const targetMatches = exactTargetHold !== undefined && exactTargetHold.generation === focusHold?.generation && exactTargetHold.state === 'open';
  const matchingHolds = focusHold
    ? displayHolds.filter((hold) => targetMatches && hold.run_id === focusHold.runId && hold.task_id === focusHold.taskId && hold.attempt_id === focusHold.attemptId && hold.hold_id === focusHold.holdId)
    : focusTaskId && focusAttemptId
      ? snapshot?.holds.filter((hold) => hold.task_id === focusTaskId && hold.attempt_id === focusAttemptId && (!runId || hold.run_id === runId))
      : [];
  const focusedHold = focusHold ? matchingHolds?.[0] : matchingHolds?.find(isActiveHold) ?? matchingHolds?.[0];
  const focusTarget = useRef<HTMLElement | null>(null);
  const focusReplyTarget = useRef<HTMLTextAreaElement | null>(null);
  const requestedFocus = useRef('');
  const consumedFocus = useRef('');
  useEffect(() => { if (active && policyParkFocusId && !expanded) setExpanded(true, 'navigation'); }, [active, expanded, policyParkFocusId, setExpanded]);
  useEffect(() => {
    if (!active || (!focusTaskId && !focusHold)) { requestedFocus.current = ''; consumedFocus.current = ''; return; }
    const key = focusHold ? `${focusHold.runId}:${focusHold.taskId}:${focusHold.attemptId}:${focusHold.holdId}:${focusHold.generation}:${focusHold.nonce}` : `${runId ?? ''}:${focusTaskId}:${focusAttemptId ?? ''}`;
    if (requestedFocus.current !== key) { requestedFocus.current = key; consumedFocus.current = ''; }
    // Consume navigation once; refreshed snapshots never reclaim manual focus.
    if (consumedFocus.current === key || !focusedHold) return;
    if (!expanded) { setExpanded(true, 'navigation'); return; }
    const destination = focusedHold.can_reply ? focusReplyTarget.current : focusTarget.current;
    if (destination ?? focusTarget.current) {
      consumedFocus.current = key;
      (destination ?? focusTarget.current)?.focus();
    }
  }, [active, expanded, focusAttemptId, focusHold, focusTaskId, focusedHold?.can_reply, focusedHold?.hold_id, runId, setExpanded]);
  const [after, setAfter] = useState<number | undefined>(); const [showSettled, setShowSettled] = useState(false); const [drafts, setDrafts] = useState<Record<string, string>>({}); const [retained, setRetained] = useState<Retained | null>(null);
  const [queryBusy, setQueryBusy] = useState(false); const [busy, setBusy] = useState(false); const [queryError, setQueryError] = useState<string | null>(null); const [mutationError, setMutationError] = useState<string | null>(null);
  const mounted = useRef(true); const queryToken = useRef(0); const mutationToken = useRef(0); const queryInFlight = useRef(false); const mutationInFlight = useRef(false); const inspectRef = useRef<() => void>(() => undefined); const queryKeyRef = useRef('');
  const queryKey = `${runId ?? ''}:${after ?? 0}:${showSettled ? 'settled' : 'active'}`; queryKeyRef.current = queryKey;
  const inspect = useCallback(async () => {
    if (external) { onRefreshProjection?.(); return; }
    if (!watching || queryInFlight.current || mutationInFlight.current) return;
    const key = queryKey; const token = ++queryToken.current; queryInFlight.current = true; setQueryBusy(true);
    try {
      const next = await client.queryDAG({ ...(runId ? { run_id: runId } : {}), ...(after === undefined ? {} : { holds_after_sequence: after }), hold_limit: 32, ...(showSettled ? { include_settled_holds: true } : {}) });
      if (mounted.current && queryToken.current === token && queryKeyRef.current === key) {
        setSnapshot(next); setQueryError(null);
      }
    } catch { /* A failed background read keeps the last observed snapshot; the bridge already logged the cause. */ }
    finally { queryInFlight.current = false; if (mounted.current && queryToken.current === token) setQueryBusy(false); if (mounted.current && queryKeyRef.current !== key && watching && !mutationInFlight.current) inspectRef.current(); }
  }, [after, client, watching, external, onRefreshProjection, queryKey, runId, showSettled]);
  inspectRef.current = () => { void inspect(); };
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; queryToken.current += 1; mutationToken.current += 1; }; }, []);
  useEffect(() => {
    queryToken.current += 1;
    if (external) return;
    if (!watching) return; setSnapshot(null); setQueryError(null);
    return subscribePushedRead(client, 'dag', async () => { inspectRef.current(); });
  }, [client, watching, external, queryKey]);
  const rule = useCallback(async (command: DAGHoldRulingCommand, hold: DAGHoldSnapshot, replay = false) => {
    if (mutationInFlight.current || (!replay && retained !== null)) return;
    const token = ++mutationToken.current; mutationInFlight.current = true; setBusy(true); setMutationError(null);
    if (!replay) setRetained({ command, hold });
    let refresh = false;
    try {
      const reply: DAGHoldMutation = await client.ruleDAGHold(command);
      if (!mounted.current || mutationToken.current !== token) return;
      if (reply.command_id !== command.command_id || reply.trace_id !== command.trace_id || reply.hold_id !== command.hold_id || reply.run_id !== command.run_id || reply.task_id !== command.task_id || reply.attempt_id !== command.expected_attempt_id) throw new Error('The hold ruling reply did not match its exact command scope.');
      // An applied ruling shows itself: the hold's card leaves on the refreshed read. Only a refusal is news.
      if (!reply.applied) { setRetained(null); setMutationError(reply.error ? `${reply.error.code}: ${reply.error.message}` : `Hold ruling refused: ${reply.disposition}.`); }
      else { setRetained(null); setMutationError(null); }
      refresh = true;
    } catch (cause) {
      refresh = true;
      if (mounted.current && mutationToken.current === token) { if (!isUnanswered(cause)) setRetained(null); setMutationError(errorText(cause)); }
    } finally { mutationInFlight.current = false; if (mounted.current && mutationToken.current === token) { setBusy(false); if (refresh) queueMicrotask(() => inspectRef.current()); } }
  }, [client, retained]);
  const command = useCallback((hold: DAGHoldSnapshot, action: DAGHoldAction): DAGHoldRulingCommand | null => {
    if (!snapshot || (external && projectionError)) return null;
    const reply = action === 'reply' ? (drafts[hold.hold_id] ?? '').trim() : undefined;
    if (action === 'reply' && (!reply || bytes(reply) > 8192)) { setMutationError('Reply must be nonblank and at most 8192 UTF-8 bytes.'); return null; }
    if (action === 'approve_proposal' && (!hold.proposal?.proposal_id || !hold.can_approve)) return null;
    return { command_id: crypto.randomUUID(), trace_id: crypto.randomUUID(), run_id: hold.run_id, task_id: hold.task_id, expected_attempt_id: hold.attempt_id, hold_id: hold.hold_id, expected_hold_generation: hold.generation, action, ...(reply === undefined ? {} : { reply }), ...(action === 'approve_proposal' && hold.proposal?.proposal_id ? { proposal_id: hold.proposal.proposal_id } : {}) };
  }, [drafts, external, projectionError, snapshot]);
  const act = useCallback((hold: DAGHoldSnapshot, action: DAGHoldAction) => { const next = command(hold, action); if (next) void rule(next, hold); }, [command, rule]);
  const retry = useCallback(() => { if (retained) void rule(retained.command, retained.hold, true); }, [retained, rule]);
  const more = snapshot?.holds_has_more && snapshot.next_hold_sequence !== undefined;
  const activeHoldCount = snapshot?.holds.filter(isActiveHold).length;
  const rulingHoldCount = globalRulings ? (globalRulings.observed ? globalRulings.count : undefined) : activeHoldCount;
  const combinedCount = (rulingHoldCount ?? 0) + (policyParkCount ?? 0) + stuckRunCount;
  const rulingBoard = rulingInbox !== undefined && rulingInbox !== null;
  const locked = busy || retained !== null || Boolean(external && projectionError);
  const reading = external ? projectionLoading : queryBusy;
  const readError = external ? projectionError : queryError;
  // Only the ruling board renders policy parks (its rulingInbox). The plain
  // section, Admin's, passes no park observation, so its worker-hold read
  // alone decides the badge and chip.
  const holdChip = snapshot?.holds.some(isActiveHold) || (policyParkCount ?? 0) > 0 ? stateFor('holding')
    : readError || policyParkError ? stateFor('failed') : snapshot ? stateFor('empty') : reading ? stateFor('loading') : stateFor('no-data');
  const settled = external ? holdView?.includeSettled ?? false : showSettled;
  const cursor = external ? holdView?.after : after;
  // The Board's ruling panel is drawn only for what waits on the person (an open hold, a parked ceiling, a held run),
  // a ruling of theirs still in flight or unanswered, or the settled history they asked for. With nothing waiting the
  // "Needs your ruling" tile already says 0, and settled history stays in Admin's holds section.
  const waitingOnPerson = displayHolds.some(isActiveHold) || (policyParkCount ?? 0) > 0 || stuckRunCount > 0;
  const ownRuling = busy || retained !== null || policyParkAttention;
  const hideEmptyRulingInbox = rulingBoard && !waitingOnPerson && !ownRuling && !settled && cursor === undefined;
  // A ruling whose answer was lost is settled once a read shows its question no longer open: nothing is left to send again.
  const retainedOpen = retained !== null && displayHolds.some((hold) => hold.run_id === retained.hold.run_id && hold.hold_id === retained.hold.hold_id && hold.generation === retained.hold.generation && hold.state === 'open');
  useEffect(() => { if (retained !== null && snapshot && !busy && !retainedOpen) setRetained(null); }, [busy, retained, retainedOpen, snapshot]);
  const changeView = (includeSettled: boolean, nextAfter?: number) => {
    if (external) { holdView?.onChange({ includeSettled, after: nextAfter }); return; }
    setShowSettled(includeSettled); setAfter(nextAfter); setSnapshot(null);
  };
  if (hideEmptyRulingInbox) return null;
  return <details className={`dagHolds${rulingBoard ? ' dagHolds--rulingInbox' : ''}`} open={expanded} onToggle={(event) => setExpanded(event.currentTarget.open)}>
    <summary className={`dagRuns__summary${rulingBoard ? ' dagHolds__rulingSummary' : ''}`}>
      {rulingBoard ? <><StatusIndicator state={stateFor('holding')} showWord={false} /><span>NEEDS YOUR RULING</span>{combinedCount > 0 && <span className="dagHolds__rulingCount">{combinedCount}{globalRulings?.pageBound || more ? '+' : ''}</span>}</> : <>
        <span>NEEDS YOUR RULING</span>
        {activeHoldCount !== undefined ? <Badge count={combinedCount} aria-label={`${combinedCount} pending ruling${combinedCount === 1 ? '' : 's'}${more ? ', more worker holds on later pages' : ''}`} /> : null}
        <StatusIndicator state={holdChip} />
      </>}
      {heldText && <span className="dagHolds__held">{heldText}</span>}
    </summary>
    <div className={`dagRuns__body${rulingBoard ? ' dagHolds__rulingBody' : ''}`}>
      {rulingInbox}
      {mutationError && <p className="dagRuns__error" role="alert"><CodedMessage text={mutationError} /></p>}
      <div className="dagRuns__toolbar">{(!external || holdView) && <button type="button" onClick={() => changeView(!settled)} disabled={busy || retained !== null}>{settled ? 'Hide settled history' : 'Show settled history'}</button>}{more && (!external || holdView) && <button type="button" onClick={() => changeView(settled, snapshot?.next_hold_sequence)} disabled={busy || retained !== null}>More holds</button>}{cursor !== undefined && <button type="button" onClick={() => changeView(settled)} disabled={busy || retained !== null}>First holds</button>}</div>
      {retained && <p className="dagRuns__warning">Your ruling was sent but its answer did not arrive. Send the same ruling again; it goes to the same question.</p>}
      {!snapshot || displayHolds.length > 0 || policyParkCount || stuckRunCount ? null : <p className="dagRuns__empty">{settled ? 'No settled rulings.' : 'Nothing is waiting for your ruling.'}</p>}
      {snapshot && displayHolds.length > 0 && <div>{displayHolds.map((hold) => <HoldCard key={`${hold.run_id}:${hold.task_id}:${hold.attempt_id}:${hold.hold_id}:${hold.generation}`} hold={hold} targetRef={hold.hold_id === focusedHold?.hold_id && hold.run_id === focusedHold?.run_id && hold.task_id === focusedHold?.task_id && hold.attempt_id === focusedHold?.attempt_id && hold.generation === focusedHold?.generation ? focusTarget : undefined} replyRef={hold.hold_id === focusedHold?.hold_id && hold.run_id === focusedHold?.run_id && hold.task_id === focusedHold?.task_id && hold.attempt_id === focusedHold?.attempt_id && hold.generation === focusedHold?.generation && focusedHold?.can_reply && !locked ? focusReplyTarget : undefined} selected={hold.hold_id === focusedHold?.hold_id && hold.run_id === focusedHold?.run_id && hold.task_id === focusedHold?.task_id && hold.attempt_id === focusedHold?.attempt_id && hold.generation === focusedHold?.generation} reply={drafts[hold.hold_id] ?? ''} locked={locked || Boolean(globalHoldKeys.has(holdKey(hold)) && globalRulings && (!globalRulings.observed || globalRulings.loading || globalRulings.stale))} onReply={(value) => setDrafts((previous) => ({ ...previous, [hold.hold_id]: value }))} onAction={act} surface={inbox ? 'board' : 'admin'} onShowRun={onShowRun} onOpenConversation={onOpenConversation} />)}</div>}
      {retained && <button type="button" onClick={retry} disabled={busy}>Send the same ruling again</button>}
    </div>
  </details>;
}

export default DAGHolds;
