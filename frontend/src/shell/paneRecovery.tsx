import { createContext, useContext, useLayoutEffect, type ReactNode } from 'react';
import type { RecoveryContext } from '../bridge/reconnectController';
import type { RefreshVisibleView, HostViewRecovery, RecoveryView } from './useHostConnection';
import { ReadInvalidated, throwReadFailures } from '../bridge/stateTopic';

export interface PaneReader {
  /** Stable source-code identifier, never a user label or credential. */
  id: string;
  refresh: RefreshVisibleView;
  /** Must fence ALL owner reads (push/manual too), without clearing drafts. */
  invalidate(): void;
  visible: boolean;
}
export interface PaneRecoveryScope {
  readonly refresh: RefreshVisibleView;
  register(reader: PaneReader): () => void;
  /** Expected IDs independently declare required reads, including not-yet-mounted ones. */
  select(required: readonly string[]): void;
  invalidate(): void;
  dispose(): void;
}
export interface PaneScopeOptions {
  pane: RecoveryView;
  /**
   * B12/section owner supplies a real committed-registration barrier. It must be
   * callable during recovering, never wait for ready. Resolve only after any
   * read-driven auto-selection has committed its layout registrations.
   * A microtask/sleep alone is NOT evidence of a React commit.
   */
  settleMounted(): Promise<void>;
}
type Entry = { token: symbol; reader: PaneReader };
const safeID = (value: string) => {
  if (!/^[a-zA-Z0-9_.:-]{1,80}$/.test(value)) throw new Error('Invalid recovery reader identifier.');
  return value;
};
/**
 * Membership only: no host client, response cache, draft or UI state authority.
 * Selected IDs are readiness prerequisites; visible optional readers also drain.
 * Hidden registrations stay mounted but are fenced. Before exposing a retained
 * section, select it and await refresh while its observations remain covered.
 * Register from layout effects regardless of ready; stable completion is the
 * explicit settleMounted barrier, not "some effect probably ran".
 */
export function createPaneRecoveryScope(options: PaneScopeOptions): PaneRecoveryScope {
  const members = new Map<string, Entry>();
  let selected = new Set<string>(), revision = 0, alive = true;
  let attempt = new AbortController();
  const changed = () => { revision++; };
  const invalidate = () => {
    attempt.abort(); attempt = new AbortController(); changed();
    for (const { reader } of members.values()) reader.invalidate();
  };
  const refresh: RefreshVisibleView = async (epoch, context) => {
    attempt.abort(); attempt = new AbortController();
    const ownSignal = attempt.signal;
    const current = () => alive && !ownSignal.aborted && !context.signal.aborted
      && epoch === context.epoch && context.isCurrent();
    const check = () => { if (!current()) throw new ReadInvalidated(); };
    check();
    // Hidden observations are stale even when they are not readiness prerequisites.
    for (const { reader } of members.values()) if (!reader.visible && !selected.has(reader.id)) reader.invalidate();
    let cancel!: () => void;
    const cancelled = new Promise<never>((_, reject) => { cancel = () => reject(new ReadInvalidated()); });
    ownSignal.addEventListener('abort', cancel, { once: true });
    context.signal.addEventListener('abort', cancel, { once: true });
    const drain = async () => {
      const errors: unknown[] = [];
      let observed: number;
      do {
        await options.settleMounted(); check();
        observed = revision;
        const required = [...selected];
        // No implicit empty-success default: parent must declare its actual required owners.
        if (!required.length) throw new Error('Required pane readers were not declared.');
        const missing = required.filter(id => !members.has(id));
        const readers = [...members.values()].filter(({ reader }) => reader.visible || selected.has(reader.id));
        const results = await Promise.allSettled(readers.map(async entry => {
          const { reader } = entry;
          const admitted = revision;
          const readerCurrent = () => current() && revision === admitted
            && members.get(reader.id)?.token === entry.token
            && (entry.reader.visible || selected.has(reader.id));
          const guarded: RecoveryContext = { ...context, isCurrent: readerCurrent };
          try {
            if (!readerCurrent()) throw new ReadInvalidated();
            await reader.refresh(epoch, guarded);
            if (!readerCurrent()) throw new ReadInvalidated();
          } catch (error) {
            console.warn('host.pane.reader_failed', { pane: options.pane, reader: reader.id,
              epoch, cause: error instanceof ReadInvalidated ? 'superseded' : 'required-read-failed' });
            throw error;
          }
        }));
        check();
        results.forEach(result => {
          if (result.status === 'rejected') {
            // A membership transition is retried, not a successful read.
            if (!(result.reason instanceof ReadInvalidated && observed !== revision)) errors.push(result.reason);
          }
        });
        await options.settleMounted(); check();
        if (observed === revision && missing.length) {
          console.warn('host.pane.registration_missing', { pane: options.pane, epoch, readers: missing,
            cause: 'required-registration-missing' });
          errors.push(new Error('Required pane reader registration missing: ' + missing.join(', ')));
        }
      } while (observed !== revision);
      throwReadFailures(errors);
      console.info('host.pane.recovered', { pane: options.pane, epoch, revision });
    };
    try { await Promise.race([drain(), cancelled]); }
    finally {
      ownSignal.removeEventListener('abort', cancel);
      context.signal.removeEventListener('abort', cancel);
    }
  };
  return {
    refresh, invalidate,
    select(required) {
      const next = new Set(required.map(safeID));
      if (next.size === selected.size && [...next].every(id => selected.has(id))) return;
      for (const id of selected) if (!next.has(id)) members.get(id)?.reader.invalidate();
      selected = next; changed();
    },
    register(reader) {
      if (!alive) throw new ReadInvalidated();
      safeID(reader.id);
      if (members.has(reader.id)) throw new Error('Duplicate recovery reader: ' + reader.id);
      const entry = { token: Symbol(reader.id), reader };
      members.set(reader.id, entry); changed();
      if (!reader.visible && !selected.has(reader.id)) reader.invalidate();
      return () => {
        if (members.get(reader.id)?.token !== entry.token) return;
        reader.invalidate(); members.delete(reader.id); changed();
      };
    },
    dispose() { if (alive) { alive = false; invalidate(); members.clear(); } },
  };
}
const PaneContext = createContext<PaneRecoveryScope | null>(null);

/** Scope is created/stably retained by the existing pane owner (including hidden drafts).
 * Provider does not dispose it: lifetime belongs to that owner, not a presentation mount.
 */
export function PaneRecoveryProvider({ scope, required, children }: {
  scope: PaneRecoveryScope; required: readonly string[]; children: ReactNode;
}) {
  // A primitive dependency avoids membership churn from inline arrays.
  const selection = JSON.stringify(required);
  useLayoutEffect(() => { scope.select(JSON.parse(selection) as string[]); }, [scope, selection]);
  return <PaneContext.Provider value={scope}>{children}</PaneContext.Provider>;
}

/** Stable callbacks (useCallback) avoid needless re-registration. Never gate on ready.
 * No scope is the explicit unmanaged/desktop path: retain the hook call/order,
 * but do not register a reader outside managed pane recovery.
 */
export function usePaneRecoveryReader(reader: PaneReader, explicitScope?: PaneRecoveryScope): void {
  const inherited = useContext(PaneContext);
  const scope = explicitScope ?? inherited;
  const { id, refresh, invalidate, visible } = reader;
  useLayoutEffect(() => {
    if (!scope) return;
    return scope.register({ id, refresh, invalidate, visible });
  }, [scope, id, refresh, invalidate, visible]);
}

/** Call above a nested Provider; nested selected sections share the parent's drain. */
export function usePaneRecoverySection(id: string, scope: PaneRecoveryScope, visible: boolean): void {
  usePaneRecoveryReader({ id, refresh: scope.refresh, invalidate: scope.invalidate, visible });
}

/** B12 retains exact-ready authority and actual pane visibility. No second HostClient. */
export function paneRecoveryAdapters(
  scopes: Record<RecoveryView, PaneRecoveryScope>,
  readyForEpoch: HostViewRecovery['readyForEpoch'],
  mountedViews: HostViewRecovery['mountedViews'],
): HostViewRecovery {
  return { readyForEpoch, mountedViews, refresh: {
    board: scopes.board.refresh, jobs: scopes.jobs.refresh, admin: scopes.admin.refresh,
  } };
}
