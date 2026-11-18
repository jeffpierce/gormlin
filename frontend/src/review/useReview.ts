/** Read triggers share one owner; command identity and replay stay in the journal. */
import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import { useReviewCommandJournal } from './useReviewCommandJournal';
import { canApproveReview } from './reviewManifest';
import { useReviewControlFlight } from './useReviewControlFlight';
import { useReviewOfferDiagnostics } from './useReviewOfferDiagnostics';
import type { ReviewSelectionOrigin } from './reviewSelection';
import { useReviewLeave } from './useReviewLeave';
import { useReviewReadOwner } from './reviewReadOwner';
import { messageOf } from './reviewReadProjection';
import { subscribeStateTopic } from '../bridge/stateTopic';
import { resendUnresolved } from './reviewPushRepair';

interface ReviewSelection {
  readonly run: string;
  readonly id: string;
  readonly target?: ReviewOpenTarget;
  readonly sequence?: number;
  readonly origin?: ReviewSelectionOrigin;
}
const NO_OFFERS: readonly string[] = [];
export function useReview(client: HostClient, enabled: boolean, runId: string,
  offered: readonly string[] = NO_OFFERS, recoveryVisible = true) {
  const journal = useReviewCommandJournal(client);
  const qualified = enabled;
  const [selection, setSelection] = useState<ReviewSelection>({ run: '', id: '' });
  const [pendingSelection, setPendingSelection] = useState<ReviewSelection | null>(null);
  const requested = pendingSelection?.run === runId ? pendingSelection : selection.run === runId ? selection : undefined;
  const selected = requested?.id ?? '';
  const target = requested?.target;
  // Read identity does not depend on presentation readiness: recovery runs before ready.
  const view = `${runId}|${JSON.stringify([target?.digest, target?.revision, target?.path, target?.location_id, requested?.sequence])}`;
  const offeredKey = offered.join(',');
  const selectionSequence = useRef(0);
  const choose = useCallback((id: string, current: () => boolean) => {
    setSelection(previous => current() && (previous.run !== runId || !previous.id)
      ? { run: runId, id, origin: 'default', sequence: requested?.sequence } : previous);
  }, [runId, requested?.sequence]);
  const reads = useReviewReadOwner({ client, enabled, visible: recoveryVisible, run: runId, view,
    selected, target, sequence: requested?.sequence, demand: selectionSequence.current, offeredKey, choose });
  const { detail, proposals, olderProposalsLoading, olderProposalsError, listSettled, patch } = reads;
  const refresh = useCallback(() => { void reads.refresh().catch(() => undefined); }, [reads.refresh]);
  const retryOlderProposals = refresh;
  const flights = useReviewControlFlight();
  const offeredUnlisted = offered.filter(id => !proposals.some(item => item.proposal_id === id));
  useReviewOfferDiagnostics(client, qualified ? runId : '', offered, listSettled ? offeredUnlisted : undefined);
  // Ordinary host pushes repair only this run's explicitly journaled review commands.
  // Recovery refreshes do not invoke this; open_editor is excluded by resendUnresolved.
  const repair = useRef({ journal, runId, qualified, recoveryVisible });
  repair.current = { journal, runId, qualified, recoveryVisible };
  const resending = useRef(new Set<string>());
  useEffect(() => {
    if (!qualified || !recoveryVisible || !runId) return;
    const resend = () => {
      const current = repair.current;
      if (current.qualified && current.recoveryVisible && current.runId === runId)
        resendUnresolved(current.journal, runId, resending.current);
    };
    const stopReview = subscribeStateTopic(client, 'review', scope => { if (scope === runId) resend(); });
    const stopConfig = subscribeStateTopic(client, 'config', resend);
    return () => { stopReview(); stopConfig(); };
  }, [client, qualified, recoveryVisible, runId]);
  const now = useRef({ view, selected });
  now.current = { view, selected };
  const isCurrent = useCallback((forView: string, forSelected: string) =>
    now.current.view === forView && now.current.selected === forSelected, []);
  const moveTo = useCallback((id: string) => {
    reads.invalidate();
    setPendingSelection(null);
    setSelection({ run: runId, id, origin: 'default', sequence: ++selectionSequence.current });
  }, [reads.invalidate, runId]);
  const left = useReviewLeave({ client, runId, selected, origin: requested?.origin ?? 'default',
    identity: `${runId}|${selected}|${requested?.sequence ?? ''}`, proposal: detail.proposal, proposals, moveTo });
  const { clearNotice } = left;
  const select = useCallback((id: string, target?: ReviewOpenTarget) => {
    clearNotice();
    reads.invalidate();
    setPendingSelection(null);
    setSelection({ run: runId, id, target, origin: 'deliberate', sequence: ++selectionSequence.current });
  }, [clearNotice, reads.invalidate, runId]);
  /** Retain a deliberate target until its run is actually observed. */
  const selectIn = useCallback((run: string, id: string, target?: ReviewOpenTarget) => {
    clearNotice();
    reads.invalidate();
    setPendingSelection({ run, id, target, origin: 'deliberate', sequence: ++selectionSequence.current });
  }, [clearNotice, reads.invalidate]);
  useEffect(() => {
    if (pendingSelection !== null && pendingSelection.run === runId) {
      setSelection(pendingSelection);
      setPendingSelection(null);
    }
  }, [pendingSelection, runId]);

  const { proposal, stale } = detail;
  const approveKey = `approve:${view}:${selected}`, editorKey = `editor:${view}:${selected}`;
  const approving = flights.busy(approveKey), openingEditor = flights.busy(editorKey);
  const canApprove = qualified && proposal !== null && !stale && canApproveReview(proposal) && !approving;
  const canOpenEditor = qualified && proposal !== null && !openingEditor;

  /** New approval of the currently observed revision only. A saved approval whose reply never came is sent again on the next push. */
  const approve = async () => {
    if (!canApprove || proposal === null || !flights.begin(approveKey)) return;
    patch(view, selected, (previous) => ({ ...previous, error: '' }));
    try { await journal.submit({ action: 'approve', proposal }, runId); if (isCurrent(view, selected)) refresh(); }
    catch (cause) { patch(view, selected, (previous) => ({ ...previous, error: messageOf(cause, 'No reply to the approval was received.') })); }
    finally { flights.end(approveKey); }
  };
  /** New editor launch for an exact path. It never stands in for a saved launch of another path. */
  const openEditor = async (path: string, locationId?: string) => {
    if (!canOpenEditor || proposal === null || !flights.begin(editorKey)) return;
    patch(view, selected, (previous) => ({ ...previous, error: '' }));
    try { const receipt = await journal.submit({ action: 'open_editor', proposal, path, ...(locationId === undefined ? {} : { location_id: locationId }) }, runId); patch(view, selected, (previous) => ({ ...previous, actions: [receipt, ...previous.actions].slice(0, 20) })); }
    catch (cause) { patch(view, selected, (previous) => ({ ...previous, error: messageOf(cause, 'No reply to the editor launch was received.') })); }
    finally { flights.end(editorKey); }
  };

  return { client, qualified, proposal, proposals, offeredUnlisted, olderProposalsLoading, olderProposalsError, retryOlderProposals, selected, select, selectIn, diffs: detail.diffs, error: detail.error || detail.readError, readError: detail.readError,
    actionError: detail.error,
    requestedFile: detail.requestedFile, leftNotice: left.notice,
    stale, loading: detail.loading, refresh, actions: detail.actions, approving, approve, canApprove, openingEditor, openEditor, canOpenEditor, journal };
}
export type ReviewModel = ReturnType<typeof useReview>;
