import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewProposal, ReviewRecovery } from '../bridge/generated/review.gen';
import type { ReviewCommandJournal } from './useReviewCommandJournal';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';

type RecoveryAction = 'reconcile' | 'repair_index' | 'reconcile_revert' | 'repair_revert';
const RECOVERY_ACTIONS: readonly RecoveryAction[] = ['reconcile', 'repair_index', 'reconcile_revert', 'repair_revert'];
const ACTION_LABEL: Record<RecoveryAction, string> = {
  reconcile: 'landing reconcile',
  repair_index: 'index synchronization',
  reconcile_revert: 'revert reconcile',
  repair_revert: 'inverse completion',
};

const resultLabel = (state: string) => ({
  pending: 'pending', running: 'running', ref_pending: 'waiting for ref', completed: 'landed',
  failed: 'failed', interrupted: 'interrupted', not_applied: 'not applied', landed: 'landed',
  merge_available: 'approved merge ready to resume', index_repair_available: 'index repair available', unresolved: 'unresolved', reverted: 'reverted',
  revert_repair_available: 'revert repair available',
}[state] ?? state);
const resultState = (state: string): 'completed' | 'failed' | 'running' | 'holding' | 'interrupted' => state === 'landed' || state === 'completed' || state === 'reverted'
  ? 'completed' : state === 'failed' ? 'failed' : state === 'running' || state === 'pending' || state === 'ref_pending'
    ? 'running' : state === 'interrupted' ? 'interrupted' : 'holding';
const repositoryName = (repository: string) => repository.replace(/[\\/]+$/, '').split(/[\\/]/).pop() || repository;

export function ReviewRecoveryPanel({ client, proposal, runId, journal, onRefresh, onObservation }: { readonly client: HostClient; readonly proposal: ReviewProposal; readonly runId: string; readonly journal: ReviewCommandJournal; readonly onRefresh: () => void; readonly onObservation?: (value: ReviewRecovery) => void }) {
  const [observation, setObservation] = useState<ReviewRecovery | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const flight = useRef(false);
  const reverting = proposal.state === 'revert_interrupted' || proposal.state === 'partially_reverted';
  // Captures the exact identity a read was issued for, so a late reply from a proposal the
  // component no longer shows (or after unmount) is dropped instead of publishing stale state.
  // Compared by value, not by reference: the ref is refreshed every render regardless of
  // whether the identity actually changed, so reference equality would misreport every reply
  // that outlives a single render as stale.
  const identity = useRef({ proposal_id: proposal.proposal_id, revision: proposal.revision, digest: proposal.digest });
  identity.current = { proposal_id: proposal.proposal_id, revision: proposal.revision, digest: proposal.digest };
  const same = (a: typeof identity.current, b: typeof identity.current) => a.proposal_id === b.proposal_id && a.revision === b.revision && a.digest === b.digest;
  const mounted = useRef(true);
  useEffect(() => () => { mounted.current = false; }, []);
  const pendingFor = (action: RecoveryAction) => journal.pending(proposal.proposal_id, action);
  useEffect(() => { setObservation(null); setError(''); }, [proposal.proposal_id, proposal.revision]);

  const inspect = async () => {
    if (flight.current) return;
    flight.current = true;
    const captured = identity.current;
    const current = () => mounted.current && same(identity.current, captured);
    setBusy(true); setError('');
    try {
      const reply = await client.reviewQuery({ action: reverting ? 'revert_recovery' : 'recovery', proposal_id: captured.proposal_id });
      if (!current()) return;
      if (reply.proposal?.revision !== captured.revision || reply.proposal.digest !== captured.digest) throw new Error('The proposal changed. Refresh before recovering it.');
      setObservation(reply.recovery ?? null);
      if (reply.recovery) onObservation?.(reply.recovery);
    } catch (cause) { if (current()) setError(cause instanceof Error ? cause.message : 'The landing state could not be inspected.'); }
    finally { flight.current = false; if (current()) setBusy(false); }
  };
  /** Retry the exact saved command for this one action; it never substitutes another action's command. */
  const retry = async (action: RecoveryAction) => {
    const pending = pendingFor(action);
    if (!pending || flight.current) return;
    flight.current = true; setBusy(true); setError('');
    try { const receipt = await journal.retry(pending); if (receipt.state === 'interrupted') setError(receipt.error || 'The outcome was interrupted.'); onRefresh(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : 'No recovery response was received. Retry keeps the same command identity.'); }
    finally { flight.current = false; setBusy(false); }
  };
  /** A current human action always has its own command; exact old retries stay explicit. */
  const act = async (action: RecoveryAction) => {
    if (flight.current) return;
    flight.current = true; setBusy(true); setError('');
    try { const receipt = await journal.submit({ action, proposal }, runId); if (receipt.state === 'interrupted') setError(receipt.error || 'The outcome was interrupted.'); onRefresh(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : 'No recovery response was received. Retry keeps the same command identity.'); }
    finally { flight.current = false; setBusy(false); }
  };
  const controlsDisabled = busy;
  const reconcileAction = reverting ? 'reconcile_revert' : 'reconcile';
  const repositoryResults = observation?.repository_results;
  const hasRepositoryResults = Boolean(repositoryResults?.length);
  const repositoryStatus = repositoryResults?.map((item) => `${item.repository}: ${resultLabel(item.state)}`).join(' · ');
  const visibleRepositoryStatus = repositoryResults?.map((item) => `${repositoryName(item.repository)}: ${resultLabel(item.state)}`).join(' · ');
  return <div className="reviewPane__recovery" aria-label={reverting ? 'Revert recovery' : 'Landing recovery'}>
    <div className="reviewPane__recoveryStatus">{hasRepositoryResults
      ? <span role="status" title={repositoryStatus} aria-label={repositoryStatus}>{visibleRepositoryStatus}</span>
      : observation
        ? <><span role="status">{resultLabel(observation.state)}</span><span aria-hidden="true"><StatusIndicator state={stateFor(resultState(observation.state))} showWord={false} /></span></>
        : <><StatusIndicator state={stateFor('holding')} /><strong>{reverting ? 'Resolve the revert outcome' : 'Resolve the landing outcome'}</strong></>}
      <button disabled={controlsDisabled} onClick={() => void inspect()}>Inspect current state</button>
    </div>
    {observation && <>
      {observation.state === 'merge_available' && <button disabled={controlsDisabled} onClick={() => void act('reconcile')}>Resume approved merge onto base branch</button>}
      {observation.state === 'index_repair_available' && <button disabled={controlsDisabled} onClick={() => void act('repair_index')}>Synchronize approved index entries</button>}
      {observation.state === 'revert_repair_available' && <button disabled={controlsDisabled} onClick={() => void act('repair_revert')}>Complete retained inverse in index and files</button>}
      {['landed', 'not_applied', 'reverted', 'partially_landed', 'partially_reverted'].includes(observation.state) && <button disabled={controlsDisabled} onClick={() => void act(reconcileAction)}>{observation.state.startsWith('partially_') ? 'Record repository outcomes' : reverting ? (observation.state === 'reverted' ? 'Record verified revert' : 'Return to landed change') : (observation.state === 'landed' ? 'Record verified landing' : 'Return to proposal')}</button>}
    </>}
    {RECOVERY_ACTIONS.filter((action) => pendingFor(action) !== undefined).map((action) => <button key={action} disabled={controlsDisabled} onClick={() => void retry(action)}>Retry saved {ACTION_LABEL[action]} (revision {pendingFor(action)?.revision})</button>)}
    {error && <p role="alert"><CodedMessage text={error} /></p>}
  </div>;
}
