import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewActionReceipt, ReviewFileDiff, ReviewProposal } from '../bridge/generated/review.gen';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import { useReviewCommandJournal } from './useReviewCommandJournal';
import { canApproveReview, resolveReviewRequestedFile, reviewFileKey, reviewManifest, type ReviewManifestFile } from './reviewManifest';
import { IdleBackoff } from '../bridge/idleBackoff';
import { useReviewControlFlight } from './useReviewControlFlight';
import { useReviewOfferDiagnostics } from './useReviewOfferDiagnostics';
import { blankOlder, mergeById, mergeLatestById, noteOlderHistory, type OlderPage, type OlderWalk } from './reviewHistoryPages';
import { defaultReviewSelection, REVIEW_SETTLING as SETTLING, type ReviewSelectionOrigin } from './reviewSelection';
import { useReviewLeave } from './useReviewLeave';
import type { RecoveryContext } from '../bridge/reconnectController';
import { usePaneRecoveryReader } from '../shell/paneRecovery';
import { ReadInvalidated } from '../bridge/stateTopic';
const proposalKey = (item: ReviewProposal) => `${item.proposal_id}:${item.revision}:${item.digest}:${item.state}`;
const diffKey = (item: ReviewProposal) => `${item.proposal_id}:${item.digest}`;
const listSignature = (items: readonly ReviewProposal[], hasMore: boolean, nextCursor?: string) => `${items.map(proposalKey).join(',')}|${hasMore}|${nextCursor ?? ''}`;
const same = (left: unknown, right: unknown) => JSON.stringify(left) === JSON.stringify(right);
const SUPERSEDED = Symbol('review read superseded');
const validCursor = (cursor: unknown): cursor is string => typeof cursor === 'string' && /^[1-9]\d*$/.test(cursor);
const messageOf = (cause: unknown, fallback: string) => cause instanceof Error ? cause.message : (typeof cause === 'object' && cause !== null && 'message' in cause ? String((cause as { message: unknown }).message) : fallback);
interface Detail {
  readonly view: string; readonly selected: string; readonly proposal: ReviewProposal | null; readonly actions: readonly ReviewActionReceipt[];
  readonly diffs: ReadonlyMap<string, ReviewFileDiff>; readonly readError: string; readonly stale: boolean; readonly loading: boolean; readonly error: string;
  readonly requestedFile?: ReviewManifestFile & { readonly sequence?: number };
}
const NO_DIFFS: ReadonlyMap<string, ReviewFileDiff> = new Map();
const NO_OFFERS: readonly string[] = [];
const blank = (view: string, selected: string, waiting: boolean): Detail => ({ view, selected, proposal: null, actions: [], diffs: NO_DIFFS, readError: '', stale: waiting, loading: waiting, error: '' });
interface ReviewSelection { readonly run: string; readonly id: string; readonly target?: ReviewOpenTarget; readonly sequence?: number; readonly origin?: ReviewSelectionOrigin }
export function useReview(client: HostClient, enabled: boolean, runId: string, offered: readonly string[] = NO_OFFERS, recoveryVisible = true) {
  const journal = useReviewCommandJournal(client);
  const qualified = enabled;
  const [selection, setSelection] = useState<ReviewSelection>({ run: '', id: '' });
  const [pendingSelection, setPendingSelection] = useState<ReviewSelection | null>(null);
  const requested = pendingSelection?.run === runId ? pendingSelection : selection.run === runId ? selection : undefined;
  const selected = requested?.id ?? ''; const target = requested?.target;
  const view = `${qualified ? 'enabled' : 'disabled'}|${runId}|${JSON.stringify([target?.digest, target?.revision, target?.path, target?.location_id, requested?.sequence])}`;
  const offeredKey = offered.join(',');
  const selectionSequence = useRef(0);
  const [list, setList] = useState<{ readonly view: string; readonly offeredKey: string; readonly proposals: readonly ReviewProposal[]; readonly currentProposals: readonly ReviewProposal[]; readonly hasMore: boolean; readonly anchorCursor?: string }>({ view: '', offeredKey: '', proposals: [], currentProposals: [], hasMore: false });
  const [older, setOlder] = useState<OlderPage>(() => blankOlder(''));
  const [olderRetryId, setOlderRetryId] = useState(0); const historyAnchor = useRef<{ readonly view: string; readonly cursor: string } | null>(null);
  const olderWalk = useRef<OlderWalk | null>(null); const [stored, setStored] = useState<Detail>(() => blank('', '', false));
  const [refreshId, setRefreshId] = useState(0); const flights = useReviewControlFlight();
  const detail = stored.view === view && stored.selected === selected ? stored : blank(view, selected, qualified && selected !== ''); const history = list.view === view ? mergeLatestById(list.proposals, older.view === view ? older.proposals : []) : [];
  const proposals = list.view === view ? mergeById(list.currentProposals, history) : []; const olderProposalsLoading = older.view === view && older.loading;
  const olderProposalsError = older.view === view ? older.error : '';
  const offeredUnlisted = offered.filter((id) => !proposals.some((item) => item.proposal_id === id)); const listSettled = list.view === view && list.offeredKey === offeredKey && (!list.hasMore || (older.view === view && older.complete));
  useReviewOfferDiagnostics(client, qualified ? runId : '', offered, listSettled ? offeredUnlisted : undefined);
  const now = useRef({ view, selected, detail }); now.current = { view, selected, detail };
  const completedDiff = useRef(''); const metadataFlight = useRef<Promise<unknown> | null>(null), ownerEpoch = useRef(0), ownerAlive = useRef(true);
  useEffect(() => { ownerAlive.current = true; return () => { ownerAlive.current = false; ownerEpoch.current++; }; }, []);
  const isCurrent = useCallback((forView: string, forSelected: string) => now.current.view === forView && now.current.selected === forSelected, []);
  const patch = useCallback((forView: string, forSelected: string, change: (previous: Detail) => Detail) => {
    if (!isCurrent(forView, forSelected)) return;
    setStored((previous) => change(previous.view === forView && previous.selected === forSelected ? previous : blank(forView, forSelected, false)));
  }, [isCurrent]);
  const refresh = useCallback(() => setRefreshId((id) => id + 1), []);
  const retryOlderProposals = useCallback(() => { setOlderRetryId((id) => id + 1); refresh(); }, [refresh]);
  const moveTo = useCallback((id: string) => { setPendingSelection(null); setSelection({ run: runId, id, origin: 'default', sequence: ++selectionSequence.current }); }, [runId]);
  const left = useReviewLeave({ client, runId, selected, origin: requested?.origin ?? 'default', identity: `${runId}|${selected}|${requested?.sequence ?? ''}`, proposal: detail.proposal, proposals, moveTo });
  const { clearNotice } = left;
  const select = useCallback((id: string, target?: ReviewOpenTarget) => { clearNotice(); setPendingSelection(null); setSelection({ run: runId, id, target, origin: 'deliberate', sequence: ++selectionSequence.current }); }, [clearNotice, runId]);
  const selectIn = useCallback((run: string, id: string, target?: ReviewOpenTarget) => { clearNotice(); setPendingSelection({ run, id, target, origin: 'deliberate', sequence: ++selectionSequence.current }); }, [clearNotice]);
  useEffect(() => { if (pendingSelection !== null && pendingSelection.run === runId) { setSelection(pendingSelection); setPendingSelection(null); } }, [pendingSelection, runId]);
  const readProposal = useCallback(async (proposalId: string, stillCurrent: () => boolean) => {
    while (metadataFlight.current !== null) await metadataFlight.current;
    if (!stillCurrent()) throw SUPERSEDED;
    const request = client.reviewQuery({ action: 'proposal', proposal_id: proposalId });
    const flight = request.then(() => undefined, () => undefined);
    metadataFlight.current = flight;
    try { return await request; } finally { if (metadataFlight.current === flight) metadataFlight.current = null; }
  }, [client]);
  const recover = useCallback(async (_epoch: number, context: RecoveryContext) => {
    const generation = ++ownerEpoch.current;
    const forView = view, forSelected = selected;
    const current = () => ownerAlive.current && ownerEpoch.current === generation && context.isCurrent()
      && context.epoch === _epoch && now.current.view === forView && now.current.selected === forSelected;
    const check = () => { if (!current()) throw new ReadInvalidated(); };
    if (!qualified || !runId) throw new ReadInvalidated();
    check();
    const page = await client.reviewQuery({ action: 'list', run_id: runId }); check();
    const items = page.proposals ?? [];
    if (selected) {
      const reply = await readProposal(selected, current); check();
      if (!reply.proposal || reply.proposal.proposal_id !== selected || reply.proposal.run_id !== runId)
        throw new Error('The selected proposal no longer matches this run.');
      const proposal = reply.proposal;
      if ((target?.digest !== undefined && proposal.digest !== target.digest) || (target?.revision !== undefined && proposal.revision < target.revision))
        throw new Error('The selected proposal no longer matches the requested artifact change.');
      const diffs = new Map<string, ReviewFileDiff>();
      for (const file of reviewManifest(proposal)) {
        check();
        const fileReply = await client.reviewQuery({ action: 'file', proposal_id: selected, path: file.path, ...(file.location_id === undefined ? {} : { location_id: file.location_id }) });
        check();
        if (!fileReply.diff) throw new Error('The retained diff was not returned.');
        diffs.set(reviewFileKey(file), fileReply.diff);
      }
      setStored(previous => current() ? ({ ...previous, view: forView, selected: forSelected, proposal, actions: reply.actions ?? [], diffs, stale: false, readError: '', loading: false }) : previous);
      check();
      completedDiff.current = diffKey(proposal);
    }
    check();
    if (historyAnchor.current?.view !== view) historyAnchor.current = null;
    if (page.has_more && validCursor(page.next_cursor) && historyAnchor.current === null) historyAnchor.current = { view, cursor: page.next_cursor };
    setList(previous => current() ? { view, offeredKey, proposals: mergeById(items, previous.view === view ? previous.proposals : []), currentProposals: items,
      hasMore: page.has_more, anchorCursor: historyAnchor.current?.view === view ? historyAnchor.current.cursor : undefined } : previous);
    if (!selected) { const first = defaultReviewSelection(items); if (first) setSelection(previous => current() && (previous.run !== runId || !previous.id) ? { run: runId, id: first, origin: 'default' } : previous); }
    check();
  }, [client, offeredKey, qualified, readProposal, runId, selected, target?.digest, target?.revision, view]);
  const invalidateRecovery = useCallback(() => { ownerEpoch.current++; }, []);
  usePaneRecoveryReader({ id: 'review', refresh: recover, invalidate: invalidateRecovery, visible: recoveryVisible });
  useEffect(() => {
    if (!qualified || !runId) return;
    let alive = true; let busy = false; // Per-effect flight: an old completion cannot release a newer scope's flight.
    let timer: ReturnType<typeof setTimeout> | undefined; const idle = new IdleBackoff(2000, 10_000);
    const current = () => alive && isCurrent(view, selected);
    const schedule = () => { if (alive) timer = setTimeout(() => void poll(), idle.delayMs()); };
    const poll = async () => {
      if (!alive || busy) return;
      busy = true;
      try {
        const reply = await client.reviewQuery({ action: 'list', run_id: runId });
        if (!current()) return;
        const items = reply.proposals ?? [];
        if (historyAnchor.current?.view !== view) historyAnchor.current = null;
        if (reply.has_more && validCursor(reply.next_cursor) && historyAnchor.current === null)
          historyAnchor.current = { view, cursor: reply.next_cursor };
        idle.observe(listSignature(items, reply.has_more, reply.next_cursor));
        setList((previous) => {
          const anchorCursor = historyAnchor.current?.view === view ? historyAnchor.current.cursor : undefined; const proposals = mergeById(items, previous.view === view ? previous.proposals : []);
          return previous.view === view && previous.offeredKey === offeredKey && previous.proposals.length === proposals.length
            && previous.proposals.every((item, index) => proposalKey(item) === proposalKey(proposals[index] as ReviewProposal))
            && previous.hasMore === reply.has_more && previous.anchorCursor === anchorCursor && same(previous.currentProposals, items)
            ? previous : { view, offeredKey, proposals, currentProposals: items, hasMore: reply.has_more, anchorCursor };
        });
        if (selected === '') { const first = defaultReviewSelection(items); if (first !== '') setSelection((previous) => previous.run === runId && previous.id !== '' ? previous : { run: runId, id: first, origin: 'default' }); return; }
        const observed = now.current.detail.proposal;
        const listed = items.find((item) => item.proposal_id === selected);
        if (!listed && !reply.has_more) {
          patch(view, selected, (previous) => ({ ...previous, stale: true, readError: 'The selected proposal is no longer listed for this run. Refresh to reconcile.' }));
        } else if (observed && (listed ? listed.digest === observed.digest : reply.has_more) && !SETTLING.includes(observed.state)) {
          const fresh = await readProposal(selected, current);
          if (!current()) return;
          if (!fresh.proposal || fresh.proposal.proposal_id !== selected || fresh.proposal.run_id !== runId) throw new Error('The retained change identity no longer matches this run.');
          const next = fresh.proposal; const nextActions = fresh.actions ?? [];
          patch(view, selected, (previous) => {
            const settled = !previous.loading && completedDiff.current === diffKey(next);
            return { ...previous, proposal: same(previous.proposal, next) ? previous.proposal : next, actions: same(previous.actions, nextActions) ? previous.actions : nextActions,
              ...(settled ? { stale: false, readError: '' } : {}) };
          });
        } else if (observed && listed && listed.digest !== observed.digest) {
          patch(view, selected, (previous) => ({ ...previous, stale: true, readError: 'The selected proposal changed. Refresh to load its new immutable diff.' }));
        }
      } catch (cause: unknown) {
        if (cause !== SUPERSEDED && current()) patch(view, selected, (previous) => ({ ...previous, stale: previous.proposal !== null || previous.stale, readError: messageOf(cause, 'Could not read proposed changes.') }));
      } finally { busy = false; schedule(); }
    };
    void poll();
    return () => { alive = false; if (timer !== undefined) clearTimeout(timer); };
  }, [client, isCurrent, patch, qualified, readProposal, runId, selected, view, refreshId, offeredKey]);
  useEffect(() => {
    if (!qualified || !runId || list.view !== view) return;
    if (!list.hasMore) {
      olderWalk.current = { view, cursor: historyAnchor.current?.view === view ? historyAnchor.current.cursor : '', retryId: olderRetryId, active: false, outcome: 'complete' };
      setOlder((previous) => ({ view, proposals: previous.view === view ? previous.proposals : [], loading: false, error: '', complete: true }));
      return;
    }
    const startCursor = historyAnchor.current?.view === view && validCursor(historyAnchor.current.cursor) ? historyAnchor.current.cursor : undefined;
    if (startCursor === undefined) {
      noteOlderHistory(runId, 'missing_first_page_cursor', 0, 0, 'warn');
      setOlder((previous) => ({ view, proposals: previous.view === view ? previous.proposals : [], loading: false,
        error: 'The review list reported older proposals without a page cursor. Refresh to try again.', complete: false }));
      return;
    }
    const previousWalk = olderWalk.current;
    if (previousWalk?.view === view && previousWalk.cursor === startCursor && previousWalk.retryId === olderRetryId && previousWalk.outcome !== 'cancelled') return;
    const owner: OlderWalk = { view, cursor: startCursor, retryId: olderRetryId, active: true, outcome: 'active' };
    olderWalk.current = owner;
    const current = () => owner.active && olderWalk.current === owner && now.current.view === view;
    setOlder((previous) => ({ view, proposals: previous.view === view ? previous.proposals : [], loading: true, error: '', complete: false }));
    const walk = async () => {
      let cursor: string | undefined = owner.cursor;
      const seenCursors = new Set([owner.cursor]);
      let collected: ReviewProposal[] = [];
      let pages = 0;
      try {
        while (current() && cursor !== undefined) {
          const reply = await client.reviewQuery({ action: 'list', run_id: runId, cursor });
          if (!current()) return;
          const page = reply.proposals ?? [];
          if (page.length === 0 && reply.has_more) throw new Error('Older retained review history returned an empty page. Refresh to retry.');
          collected = collected.concat(page);
          pages += 1;
          if (!reply.has_more) { cursor = undefined; break; }
          const nextCursor = reply.next_cursor;
          if (!validCursor(nextCursor) || seenCursors.has(nextCursor))
            throw new Error('Older retained review history returned a missing or repeated page cursor. Refresh to retry.');
          seenCursors.add(nextCursor);
          cursor = nextCursor;
        }
        if (!current()) return;
        owner.active = false; owner.outcome = 'complete';
        noteOlderHistory(runId, 'complete', pages, collected.length);
        setOlder((previous) => ({ view, proposals: mergeLatestById(previous.view === view ? previous.proposals : [], collected), loading: false,
          error: '', complete: true }));
      } catch (cause) {
        if (!current()) return;
        owner.active = false; owner.outcome = 'failed';
        noteOlderHistory(runId, 'read_failed', pages, collected.length, 'warn');
        setOlder((previous) => ({ view, proposals: mergeLatestById(previous.view === view ? previous.proposals : [], collected),
          loading: false, error: messageOf(cause, 'Older retained proposals could not be read.'), complete: false }));
      }
    };
    void walk();
    return () => {
      if (!owner.active) return;
      owner.active = false; owner.outcome = 'cancelled';
      noteOlderHistory(runId, 'cancelled', 0, 0);
      setOlder((previous) => previous.view === view && previous.loading ? { ...previous, loading: false } : previous);
    };
  }, [client, list.anchorCursor, list.hasMore, list.view, olderRetryId, qualified, runId, view]);
  useEffect(() => {
    completedDiff.current = '';
    if (!qualified || !selected) return;
    let alive = true;
    const current = () => alive && isCurrent(view, selected);
    setStored(blank(view, selected, true));
    const load = async () => {
      const reply = await readProposal(selected, current);
      if (!current()) return;
      if (!reply.proposal || reply.proposal.proposal_id !== selected || reply.proposal.run_id !== runId) throw new Error('The selected change does not belong to this run.');
      const item = reply.proposal;
      if ((target?.digest !== undefined && item.digest !== target.digest) || (target?.revision !== undefined && item.revision < target.revision)) throw new Error('The loaded review does not match the exact artifact change.');
      const requestedFile = target?.path === undefined ? undefined : resolveReviewRequestedFile(item, target);
      if (target?.path !== undefined && requestedFile === undefined) throw new Error('The selected artifact file is not in this retained change.');
      patch(view, selected, (previous) => ({ ...previous, proposal: item, actions: reply.actions ?? [],
        requestedFile: requestedFile === undefined ? undefined : { ...requestedFile, sequence: requested?.sequence } }));
      for (const file of reviewManifest(item)) {
        if (!current()) return;
        const fileReply = await client.reviewQuery({ action: 'file', proposal_id: selected, path: file.path, ...(file.location_id === undefined ? {} : { location_id: file.location_id }) });
        if (!current()) return;
        if (!fileReply.diff) throw new Error('The retained diff was not returned.');
        const diff = fileReply.diff;
        patch(view, selected, (previous) => ({ ...previous, diffs: new Map(previous.diffs).set(reviewFileKey(file), diff) }));
      }
      if (!current()) return;
      completedDiff.current = diffKey(item);
      patch(view, selected, (previous) => ({ ...previous, stale: false, readError: '' }));
    };
    void load().catch((cause: unknown) => { if (cause !== SUPERSEDED && current()) patch(view, selected, (previous) => ({ ...previous, stale: true, readError: messageOf(cause, 'Could not read the retained diff.') })); })
      .finally(() => { if (current()) patch(view, selected, (previous) => ({ ...previous, loading: false })); });
    return () => { alive = false; };
  }, [client, isCurrent, patch, qualified, readProposal, runId, selected, view, refreshId, target?.digest, target?.revision, target?.path, target?.location_id]);
  const settlingId = detail.proposal !== null && SETTLING.includes(detail.proposal.state) ? detail.proposal.proposal_id : '';
  useEffect(() => {
    if (!qualified || settlingId === '') return;
    let alive = true; let timer: ReturnType<typeof setTimeout>;
    const current = () => alive && isCurrent(view, selected);
    const observe = async () => {
      try {
        const reply = await readProposal(settlingId, current);
        if (!current()) return;
        if (!reply.proposal) throw new Error('Landing observation returned no change.');
        const next = reply.proposal; const nextActions = reply.actions ?? [];
        patch(view, selected, (previous) => ({ ...previous, proposal: same(previous.proposal, next) ? previous.proposal : next, actions: same(previous.actions, nextActions) ? previous.actions : nextActions,
          ...(completedDiff.current === diffKey(next) ? { stale: false, readError: '' } : {}) }));
        if (SETTLING.includes(next.state)) timer = setTimeout(() => void observe(), 1500);
      } catch (cause) { if (cause !== SUPERSEDED && current()) patch(view, selected, (previous) => ({ ...previous, stale: true, readError: messageOf(cause, 'Landing outcome could not be read. Refresh to reconcile.') })); }
    };
    timer = setTimeout(() => void observe(), 1000);
    return () => { alive = false; clearTimeout(timer); };
  }, [isCurrent, patch, qualified, readProposal, selected, settlingId, view]);
  const { proposal, stale } = detail;
  const approveKey = `approve:${view}:${selected}`, editorKey = `editor:${view}:${selected}`;
  const approving = flights.busy(approveKey), openingEditor = flights.busy(editorKey);
  const canApprove = qualified && proposal !== null && !stale && canApproveReview(proposal) && !approving;
  const canOpenEditor = qualified && proposal !== null && !openingEditor;
  const approve = async () => {
    if (!canApprove || proposal === null || !flights.begin(approveKey)) return;
    patch(view, selected, (previous) => ({ ...previous, error: '' }));
    try { await journal.submit({ action: 'approve', proposal }, runId); if (isCurrent(view, selected)) refresh(); }
    catch (cause) { patch(view, selected, (previous) => ({ ...previous, error: messageOf(cause, 'No approval response was received. Retry the exact request in Details.') })); }
    finally { flights.end(approveKey); }
  };
  const openEditor = async (path: string, locationId?: string) => {
    if (!canOpenEditor || proposal === null || !flights.begin(editorKey)) return;
    patch(view, selected, (previous) => ({ ...previous, error: '' }));
    try { const receipt = await journal.submit({ action: 'open_editor', proposal, path, ...(locationId === undefined ? {} : { location_id: locationId }) }, runId); patch(view, selected, (previous) => ({ ...previous, actions: [receipt, ...previous.actions].slice(0, 20) })); }
    catch (cause) { patch(view, selected, (previous) => ({ ...previous, error: messageOf(cause, 'No editor launch response was received. Retry the exact request in Details.') })); }
    finally { flights.end(editorKey); }
  };
  return { client, qualified, proposal, proposals, offeredUnlisted, olderProposalsLoading, olderProposalsError, retryOlderProposals, selected, select, selectIn, diffs: detail.diffs, error: detail.error || detail.readError, readError: detail.readError,
    requestedFile: detail.requestedFile, leftNotice: left.notice,
    stale, loading: detail.loading, refresh, actions: detail.actions, approving, approve, canApprove, openingEditor, openEditor, canOpenEditor, journal };
}
export type ReviewModel = ReturnType<typeof useReview>;
