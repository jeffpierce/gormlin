/**
 * Review observations for one run.
 *
 * Every observation is tagged with the identity it was read under (enabled
 * lifetime, run and selected proposal). A
 * render whose identity differs sees empty, non-actionable state immediately,
 * before any passive cleanup runs, and every awaited read rechecks that
 * identity before it may publish. Host command identity owns replay; optional
 * local history never decides whether a current action may be submitted.
 */
import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewActionReceipt, ReviewFileDiff, ReviewProposal } from '../bridge/generated/review.gen';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import { useReviewCommandJournal } from './useReviewCommandJournal';
import { canApproveReview, resolveReviewRequestedFile, reviewFileKey, reviewManifest, type ReviewManifestFile } from './reviewManifest';
import { IdleBackoff } from '../bridge/idleBackoff';
import { useReviewControlFlight } from './useReviewControlFlight';
import { useReviewOfferDiagnostics } from './useReviewOfferDiagnostics';

const proposalKey = (item: ReviewProposal) => `${item.proposal_id}:${item.revision}:${item.digest}:${item.state}`;
const diffKey = (item: ReviewProposal) => `${item.proposal_id}:${item.digest}`;
const listSignature = (items: readonly ReviewProposal[], hasMore: boolean, nextCursor?: string) => `${items.map(proposalKey).join(',')}|${hasMore}|${nextCursor ?? ''}`;
const same = (left: unknown, right: unknown) => JSON.stringify(left) === JSON.stringify(right);
const SETTLING = ['approved', 'landing', 'revert_queued', 'reverting'];
const SUPERSEDED = Symbol('review read superseded');
const messageOf = (cause: unknown, fallback: string) => cause instanceof Error ? cause.message : (typeof cause === 'object' && cause !== null && 'message' in cause ? String((cause as { message: unknown }).message) : fallback);
// changeset-review.v1.md, "Retained proposal pagination": at most 50 per page,
// descending sequence order; a page bound this generous is a host anomaly, not
// an ordinary run's history, so it stops the walk rather than looping forever.
const OLDER_PAGE_CAP = 40;
const mergeById = (base: readonly ReviewProposal[], incoming: readonly ReviewProposal[]): readonly ReviewProposal[] => {
  const seen = new Set(base.map((item) => item.proposal_id));
  const merged = base.slice();
  for (const item of incoming) if (!seen.has(item.proposal_id)) { seen.add(item.proposal_id); merged.push(item); }
  return merged;
};
interface OlderPage { readonly view: string; readonly proposals: readonly ReviewProposal[]; readonly loading: boolean; readonly error: string; readonly complete: boolean }
const blankOlder = (view: string): OlderPage => ({ view, proposals: [], loading: false, error: '', complete: true });

interface Detail {
  readonly view: string; readonly selected: string; readonly proposal: ReviewProposal | null; readonly actions: readonly ReviewActionReceipt[];
  readonly diffs: ReadonlyMap<string, ReviewFileDiff>; readonly readError: string; readonly stale: boolean; readonly loading: boolean; readonly error: string;
  readonly requestedFile?: ReviewManifestFile & { readonly sequence?: number };
}
const NO_DIFFS: ReadonlyMap<string, ReviewFileDiff> = new Map();
const NO_OFFERS: readonly string[] = [];
const blank = (view: string, selected: string, waiting: boolean): Detail => ({ view, selected, proposal: null, actions: [], diffs: NO_DIFFS, readError: '', stale: waiting, loading: waiting, error: '' });
interface ReviewSelection { readonly run: string; readonly id: string; readonly target?: ReviewOpenTarget; readonly sequence?: number }

export function useReview(client: HostClient, enabled: boolean, runId: string, offered: readonly string[] = NO_OFFERS) {
  const journal = useReviewCommandJournal(client);
  const qualified = enabled;
  const [selection, setSelection] = useState<ReviewSelection>({ run: '', id: '' });
  const [pendingSelection, setPendingSelection] = useState<ReviewSelection | null>(null);
  const requested = pendingSelection?.run === runId ? pendingSelection : selection.run === runId ? selection : undefined;
  const selected = requested?.id ?? '';
  const target = requested?.target;
  const view = `${qualified ? 'enabled' : 'disabled'}|${runId}|${JSON.stringify([target?.digest, target?.revision, target?.path, target?.location_id, requested?.sequence])}`;
  // The run projection names each task-end changeset (offeredChangesetIds) in
  // the run mutation that records its offer; a newly named one reads the list at once.
  const offeredKey = offered.join(',');
  const selectionSequence = useRef(0);
  const [list, setList] = useState<{ readonly view: string; readonly offeredKey: string; readonly proposals: readonly ReviewProposal[]; readonly hasMore: boolean; readonly nextCursor?: string }>({ view: '', offeredKey: '', proposals: [], hasMore: false });
  const [older, setOlder] = useState<OlderPage>(() => blankOlder(''));
  const [stored, setStored] = useState<Detail>(() => blank('', '', false));
  const [refreshId, setRefreshId] = useState(0);
  const flights = useReviewControlFlight();

  // Render-time fence: state read under any other identity is not displayed and not actionable.
  const detail = stored.view === view && stored.selected === selected ? stored : blank(view, selected, qualified && selected !== '');
  // Page 1 stays live via the poll below; older pages are walked once per view
  // and merged in so a superseding/retained lookup can see a run's full history,
  // not just its newest 50 proposals (changeset-review.v1.md pagination).
  const proposals = list.view === view ? mergeById(list.proposals, older.view === view ? older.proposals : []) : [];
  const olderProposalsLoading = older.view === view && older.loading;
  const olderProposalsError = older.view === view ? older.error : '';
  // A named changeset this run's list lacks is shown as such, never as "no change";
  // once a complete list read after it still lacks it, that is logged.
  const offeredUnlisted = offered.filter((id) => !proposals.some((item) => item.proposal_id === id));
  const listSettled = list.view === view && list.offeredKey === offeredKey && (!list.hasMore || (older.view === view && older.complete));
  useReviewOfferDiagnostics(client, qualified ? runId : '', offered, listSettled ? offeredUnlisted : undefined);
  const now = useRef({ view, selected, detail }); now.current = { view, selected, detail };
  const completedDiff = useRef('');
  const metadataFlight = useRef<Promise<unknown> | null>(null);

  const isCurrent = useCallback((forView: string, forSelected: string) => now.current.view === forView && now.current.selected === forSelected, []);
  /** Publish into the tagged detail only while that exact identity is still the rendered one. */
  const patch = useCallback((forView: string, forSelected: string, change: (previous: Detail) => Detail) => {
    if (!isCurrent(forView, forSelected)) return;
    setStored((previous) => change(previous.view === forView && previous.selected === forSelected ? previous : blank(forView, forSelected, false)));
  }, [isCurrent]);
  const refresh = useCallback(() => setRefreshId((id) => id + 1), []);
  const select = useCallback((id: string, target?: ReviewOpenTarget) => { setPendingSelection(null); setSelection({ run: runId, id, target, sequence: ++selectionSequence.current }); }, [runId]);
  /** Select a proposal in a run that may not be the observed run yet; applied once that run is observed. */
  const selectIn = useCallback((run: string, id: string, target?: ReviewOpenTarget) => setPendingSelection({ run, id, target, sequence: ++selectionSequence.current }), []);
  useEffect(() => { if (pendingSelection !== null && pendingSelection.run === runId) { setSelection(pendingSelection); setPendingSelection(null); } }, [pendingSelection, runId]);

  /** Detail reads are serialized. A queued read rechecks its identity after waiting, before it may start. */
  const readProposal = useCallback(async (proposalId: string, stillCurrent: () => boolean) => {
    while (metadataFlight.current !== null) await metadataFlight.current;
    if (!stillCurrent()) throw SUPERSEDED;
    const request = client.reviewQuery({ action: 'proposal', proposal_id: proposalId });
    const flight = request.then(() => undefined, () => undefined);
    metadataFlight.current = flight;
    try { return await request; } finally { if (metadataFlight.current === flight) metadataFlight.current = null; }
  }, [client]);

  useEffect(() => {
    if (!qualified || !runId) return;
    // DECLARED EXCEPTION: Review is the one view still read on a timer (backing off while the list is unchanged).
    // Its proposals and their diffs come from the git working tree and from landing, and no host owner reports a
    // change to either, so there is nothing to push from. Moving it to a push needs one of: a working-tree watcher
    // that reports file changes under a run's worktree, or a landing owner that reports each proposal state change
    // (the review store already holds the state, but git changes outside Gormlin never reach it).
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
        idle.observe(listSignature(items, reply.has_more, reply.next_cursor));
        setList((previous) => previous.view === view && previous.offeredKey === offeredKey && previous.proposals.length === items.length
          && previous.proposals.every((item, index) => proposalKey(item) === proposalKey(items[index] as ReviewProposal))
          && previous.hasMore === reply.has_more && previous.nextCursor === reply.next_cursor
          ? previous : { view, offeredKey, proposals: items, hasMore: reply.has_more, nextCursor: reply.next_cursor });
        if (selected === '') { if (items.length > 0) setSelection((previous) => previous.run === runId && previous.id !== '' ? previous : { run: runId, id: items[0]?.proposal_id ?? '' }); return; }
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

  /**
   * Walk cursor pages once per view to retain the run's complete proposal
   * history (changeset-review.v1.md, "Retained proposal pagination"). Page 1
   * keeps refreshing above; a later publication there never reopens this
   * older-page boundary once it is complete for this view.
   */
  useEffect(() => {
    if (!qualified || !runId || list.view !== view || !list.hasMore || list.nextCursor === undefined) return;
    if (older.view === view && (older.loading || older.complete)) return;
    let alive = true;
    const startCursor = list.nextCursor;
    setOlder((previous) => ({ view, proposals: previous.view === view ? previous.proposals : [], loading: true, error: '', complete: false }));
    const walk = async () => {
      let cursor: string | undefined = startCursor;
      let collected: ReviewProposal[] = [];
      let pages = 0;
      try {
        while (alive && now.current.view === view && cursor !== undefined && pages < OLDER_PAGE_CAP) {
          const reply = await client.reviewQuery({ action: 'list', run_id: runId, cursor });
          collected = collected.concat(reply.proposals ?? []);
          pages += 1;
          cursor = reply.has_more ? reply.next_cursor : undefined;
        }
        if (!alive || now.current.view !== view) return;
        const capped = cursor !== undefined;
        setOlder((previous) => ({ view, proposals: mergeById(previous.view === view ? previous.proposals : [], collected), loading: false,
          error: capped ? 'Older retained proposals exceed the automatic page limit; some history is not shown.' : '', complete: !capped }));
      } catch (cause) {
        if (alive && now.current.view === view) setOlder((previous) => ({ view, proposals: mergeById(previous.view === view ? previous.proposals : [], collected),
          loading: false, error: messageOf(cause, 'Older retained proposals could not be read.'), complete: false }));
      }
    };
    void walk();
    return () => { alive = false; };
  }, [client, list.hasMore, list.nextCursor, list.view, older.complete, older.loading, older.view, qualified, runId, view]);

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
    // DECLARED EXCEPTION (with the list poll above): while a change is landing, its state is read on a timer. The review
    // store does land proposals, but it reports no state change to anyone, and the git outcome behind it is not
    // observed either; a push needs the landing owner to call a change hook at each state it writes.
    timer = setTimeout(() => void observe(), 1000);
    return () => { alive = false; clearTimeout(timer); };
  }, [isCurrent, patch, qualified, readProposal, selected, settlingId, view]);

  const { proposal, stale } = detail;
  const approveKey = `approve:${view}:${selected}`, editorKey = `editor:${view}:${selected}`;
  const approving = flights.busy(approveKey), openingEditor = flights.busy(editorKey);
  const canApprove = qualified && proposal !== null && !stale && canApproveReview(proposal) && !approving;
  const canOpenEditor = qualified && proposal !== null && !openingEditor;

  /** New approval of the currently observed revision only. A saved approval is retried from the retained list. */
  const approve = async () => {
    if (!canApprove || proposal === null || !flights.begin(approveKey)) return;
    patch(view, selected, (previous) => ({ ...previous, error: '' }));
    try { await journal.submit({ action: 'approve', proposal }, runId); if (isCurrent(view, selected)) refresh(); }
    catch (cause) { patch(view, selected, (previous) => ({ ...previous, error: messageOf(cause, 'No approval response was received. Retry the exact request in Details.') })); }
    finally { flights.end(approveKey); }
  };
  /** New editor launch for an exact path. It never stands in for a saved launch of another path. */
  const openEditor = async (path: string, locationId?: string) => {
    if (!canOpenEditor || proposal === null || !flights.begin(editorKey)) return;
    patch(view, selected, (previous) => ({ ...previous, error: '' }));
    try { const receipt = await journal.submit({ action: 'open_editor', proposal, path, ...(locationId === undefined ? {} : { location_id: locationId }) }, runId); patch(view, selected, (previous) => ({ ...previous, actions: [receipt, ...previous.actions].slice(0, 20) })); }
    catch (cause) { patch(view, selected, (previous) => ({ ...previous, error: messageOf(cause, 'No editor launch response was received. Retry the exact request in Details.') })); }
    finally { flights.end(editorKey); }
  };

  return { client, qualified, proposal, proposals, offeredUnlisted, olderProposalsLoading, olderProposalsError, selected, select, selectIn, diffs: detail.diffs, error: detail.error || detail.readError, readError: detail.readError,
    requestedFile: detail.requestedFile,
    stale, loading: detail.loading, refresh, actions: detail.actions, approving, approve, canApprove, openingEditor, openEditor, canOpenEditor, journal };
}
export type ReviewModel = ReturnType<typeof useReview>;
