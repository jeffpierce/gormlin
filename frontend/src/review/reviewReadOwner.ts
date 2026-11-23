import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewProposal } from '../bridge/generated/review.gen';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import type { RecoveryContext } from '../bridge/reconnectController';
import { createPushedReadController, ReadInvalidated, type PushedReadController } from '../bridge/stateTopic';
import { usePaneRecoveryReader } from '../shell/paneRecovery';
import { mergeById, noteOlderHistory } from './reviewHistoryPages';
import { defaultReviewSelection } from './reviewSelection';
import { blank, readReviewDetail, type Detail } from './reviewReadProjection';

interface Input {
  client: HostClient;
  enabled: boolean;
  visible: boolean;
  run: string;
  view: string;
  selected: string;
  target?: ReviewOpenTarget;
  sequence?: number;
  demand: number;
  offeredKey: string;
  choose(id: string, current: () => boolean): void;
}
interface Rows {
  view: string;
  proposals: readonly ReviewProposal[];
  loading: boolean;
  error: string;
  complete: boolean;
  offeredKey: string;
  commit?: symbol;
}
const validCursor = (cursor: unknown): cursor is string => typeof cursor === 'string' && /^[1-9]\d*$/.test(cursor);

/** The existing pane state has one effect-owned serial/drained read route. */
export function useReviewReadOwner(input: Input) {
  const [stored, setStored] = useState<Detail>(() => blank('', '', false));
  const [rows, setRows] = useState<Rows>({ view: '', proposals: [], loading: false,
    error: '', complete: false, offeredKey: '' });
  const latest = useRef(input);
  latest.current = input;
  const displayed = useRef(rows);
  displayed.current = rows;
  const controller = useRef<PushedReadController | null>(null);
  const revision = useRef(0);
  const publications = useRef(new Set<{
    token: symbol;
    id: string;
    view: string;
    current(): boolean;
    finish(error?: unknown): void;
  }>());
  const invalidate = useCallback(() => {
    revision.current++;
    controller.current?.invalidate();
    for (const publication of publications.current) publication.finish(new ReadInvalidated());
    setStored(previous => ({ ...previous, stale: true, loading: false }));
    setRows(previous => ({ ...previous, complete: false, loading: false }));
  }, []);
  const refresh = useCallback(() => controller.current?.refresh() ?? Promise.reject(new ReadInvalidated()), []);
  const recover = useCallback(async (epoch: number, context: RecoveryContext) => {
    if (epoch !== context.epoch || context.signal.aborted || !context.isCurrent() || !latest.current.visible)
      throw new ReadInvalidated();
    const owner = controller.current;
    if (!owner) throw new ReadInvalidated();
    const snapshot = latest.current;
    const admitted = revision.current;
    try {
      await owner.refresh(context);
      if (context.signal.aborted || !context.isCurrent() || !latest.current.visible || controller.current !== owner)
        throw new ReadInvalidated();
    } catch (cause) {
      // Failure status belongs to the still-shown identity, even if its recovery
      // signal was aborted. This never publishes observations from the failed read.
      const shown = () => controller.current === owner && admitted === revision.current
        && latest.current.view === snapshot.view && latest.current.demand === snapshot.demand;
      setStored(previous => shown() ? { ...previous, stale: true, loading: false,
        readError: 'Review observations could not be read just now. Press Refresh to try again.' } : previous);
      setRows(previous => shown() ? { ...previous, loading: false, complete: false,
        error: 'Review history could not be refreshed.' } : previous);
      throw cause;
    }
  }, []);

  // Resources and subscriptions are created only after commit, before registration.
  useLayoutEffect(() => {
    const client = input.client;
    const owner = createPushedReadController(client, [{ topic: 'review', scope: input.run }, 'config'], async guard => {
      const snapshot = latest.current;
      const admitted = revision.current;
      const current = () => guard.isCurrent() && admitted === revision.current
        && latest.current.visible && latest.current.run === snapshot.run
        && latest.current.view === snapshot.view && latest.current.demand === snapshot.demand
        && latest.current.offeredKey === snapshot.offeredKey;
      const check = () => { if (!current()) throw new ReadInvalidated(); };
      const patch = (change: (previous: Detail) => Detail) => setStored(previous => current() ? change(
        previous.view === snapshot.view && previous.selected === snapshot.selected
          ? previous : blank(snapshot.view, snapshot.selected, true)) : previous);
      try {
        check();
        // Presentation readiness is deliberately not a required-read prerequisite.
        if (!snapshot.run || (!guard.recovery && !snapshot.enabled)) throw new ReadInvalidated();
        patch(previous => ({ ...previous, stale: true, loading: true }));
        setRows(previous => current() ? { ...previous, loading: true, complete: false } : previous);
        const first = await client.reviewQuery({ action: 'list', run_id: snapshot.run });
        check();
        let items = [...(first.proposals ?? [])];
        let cursor = first.has_more ? first.next_cursor : undefined;
        const seen = new Set<string>();
        let pages = 0;
        // query.go uses row.Seq; book.loadRun reassigns it. Start a new chain on
        // EVERY pass, including resetProcessCursors, retaining rows rather than tokens.
        while (cursor !== undefined || (pages === 0 && first.has_more)) {
          if (!validCursor(cursor) || seen.has(cursor))
            throw new Error('Older review history returned a missing or repeated cursor.');
          seen.add(cursor);
          const page = await client.reviewQuery({ action: 'list', run_id: snapshot.run, cursor });
          check();
          if (!page.proposals?.length && page.has_more)
            throw new Error('Older review history returned an empty page.');
          items = [...mergeById(items, page.proposals ?? [])];
          pages++;
          if (page.has_more && !validCursor(page.next_cursor))
            throw new Error('Older review history returned no next cursor.');
          cursor = page.has_more ? page.next_cursor : undefined;
        }
        // Retained rows displaced from the first page keep their place. Any row
        // no longer in the walk still needs a fresh observation before success.
        const retained = displayed.current.view === snapshot.view ? displayed.current.proposals : [];
        const listed = new Set(items.map(item => item.proposal_id));
        for (const old of retained) {
          if (listed.has(old.proposal_id)) continue;
          const result = await client.reviewQuery({ action: 'proposal', proposal_id: old.proposal_id });
          check();
          if (!result.proposal || result.proposal.run_id !== snapshot.run || result.proposal.proposal_id !== old.proposal_id)
            throw new Error('Retained review history no longer matches this run.');
          items.push(result.proposal);
        }
        const id = snapshot.selected || defaultReviewSelection(items);
        const detail = id ? await readReviewDetail(client, snapshot.run, id, snapshot.target, snapshot.sequence, check) : null;
        check();
        const token = Symbol('review publication');
        // A real React commit barrier, not a microtask guess. The effect below
        // checks the selection/detail actually displayed before releasing it.
        let release!: () => void;
        const committed = new Promise<void>((resolve, reject) => {
          const cancel = () => publication.finish(new ReadInvalidated());
          const publication = { token, id, view: snapshot.view, current,
            finish(error?: unknown) {
              publications.current.delete(publication);
              guard.signal.removeEventListener('abort', cancel);
              if (error === undefined) resolve(); else reject(error);
            } };
          publications.current.add(publication);
          guard.signal.addEventListener('abort', cancel, { once: true });
          release = () => publication.finish(new ReadInvalidated());
        });
        // Selection follows the completed detail, never starts a detached reader.
        if (!snapshot.selected && id) snapshot.choose(id, current);
        setStored(previous => current() ? { ...blank(snapshot.view, id, false), ...detail,
          error: previous.view === snapshot.view && previous.selected === id ? previous.error : '' } : previous);
        setRows(previous => current() ? { view: snapshot.view,
          proposals: mergeById(items, previous.view === snapshot.view ? previous.proposals : []),
          loading: false, error: '', complete: true, offeredKey: snapshot.offeredKey, commit: token } : previous);
        try { await committed; } finally { release(); }
        noteOlderHistory(snapshot.run, 'complete', pages, items.length);
        check();
      } catch (cause) {
        if (current()) {
          patch(previous => ({ ...previous, stale: true, loading: false,
            readError: 'Review observations could not be read just now. Press Refresh to try again.' }));
          setRows(previous => current() ? { ...previous, loading: false, complete: false,
            error: 'Review history could not be refreshed.' } : previous);
          if (guard.recovery) console.warn('host.pane.reader_failed', { reader: 'review', epoch: guard.epoch,
            cause: cause instanceof ReadInvalidated ? 'superseded' : 'required-read-failed' });
        }
        throw cause; // Original cause remains opaque; required callers get it unchanged.
      }
    }, { initialRead: false, isCurrent: () => latest.current.visible });
    controller.current = owner;
    return () => {
      revision.current++;
      owner.dispose();
      for (const publication of publications.current) publication.finish(new ReadInvalidated());
      if (controller.current === owner) controller.current = null;
    };
  }, [input.client, input.run]);

  // Effects run after the published selection/detail commit. A leave/default
  // transition in a sibling effect invalidates before the awaited continuation.
  useEffect(() => {
    for (const publication of publications.current) {
      if (!publication.current()) { publication.finish(new ReadInvalidated()); continue; }
      if (rows.commit === publication.token && stored.view === publication.view
        && stored.selected === publication.id && input.selected === publication.id
        && !stored.stale && !stored.loading) publication.finish();
    }
  });
  useLayoutEffect(() => { invalidate(); }, [input.run, input.view, input.demand, input.visible, invalidate]);
  usePaneRecoveryReader({ id: 'review', refresh: recover, invalidate, visible: input.visible });
  // Read when the pane opens or what it shows changes; afterwards the host's review and config pushes
  // re-read it. A change made outside Gormlin (git in a terminal) is read when the person comes back to
  // this window. Nothing re-reads on a clock: each read toggles the pane's loading state, and a timed
  // re-read made "No change to review" flash every two seconds.
  useEffect(() => {
    if (!input.enabled || !input.visible || !input.run) return;
    const read = () => { void refresh().catch(() => undefined); }; // the owner marks retained observations stale
    read();
    window.addEventListener('focus', read);
    return () => window.removeEventListener('focus', read);
  }, [input.enabled, input.visible, input.run, input.view, input.demand, input.offeredKey, refresh]);

  const patch = useCallback((view: string, selected: string, change: (previous: Detail) => Detail) => {
    // Command completions retain their journal identity across read invalidation.
    // This callback is only for the existing approve/editor handlers, never reads.
    const current = () => latest.current.view === view
      && latest.current.selected === selected;
    setStored(previous => current() ? change(previous.view === view && previous.selected === selected
      ? previous : blank(view, selected, false)) : previous);
  }, []);
  return { detail: stored.view === input.view && stored.selected === input.selected
    ? stored : blank(input.view, input.selected, Boolean(input.selected)),
    proposals: rows.view === input.view ? rows.proposals : [],
    olderProposalsLoading: rows.view === input.view && rows.loading,
    olderProposalsError: rows.view === input.view ? rows.error : '',
    listSettled: rows.view === input.view && rows.complete && rows.offeredKey === input.offeredKey,
    patch, refresh, invalidate };
}
