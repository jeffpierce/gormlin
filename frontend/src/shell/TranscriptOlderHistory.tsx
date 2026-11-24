import { useLayoutEffect, useRef } from 'react';
import type { ConversationHistoryWindow } from './conversationHistory';

export interface OlderTranscriptHistory {
  readonly hasOlder: boolean;
  readonly loading: boolean;
  readonly failed: boolean;
  readonly prependCount: number;
  readonly load: (signal: AbortSignal) => Promise<void>;
}

export function olderTranscriptHistory(history: ConversationHistoryWindow | null,
  load: OlderTranscriptHistory['load']): OlderTranscriptHistory | undefined {
  return history === null ? undefined : { hasOlder: history.olderCursor !== undefined, loading: history.loadingOlder,
    failed: history.olderFailed, prependCount: history.prependCount, load };
}

interface Anchor { readonly id: string; readonly offset: number }

function visibleAnchor(viewport: HTMLElement): Anchor | null {
  const top = viewport.getBoundingClientRect().top;
  const rows = viewport.querySelectorAll<HTMLElement>('[data-transcript-row-id]');
  // Articles follow transcript order. Locate the first row whose bottom is
  // below the viewport top without measuring every article during a scroll.
  let lo = 0; let hi = rows.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (rows[mid].getBoundingClientRect().bottom <= top) lo = mid + 1;
    else hi = mid;
  }
  const row = rows[lo];
  return row ? { id: row.dataset.transcriptRowId!, offset: row.getBoundingClientRect().top - top } : null;
}

export function useTranscriptHistory(history: OlderTranscriptHistory | undefined) {
  const request = useRef<AbortController | null>(null);
  const anchor = useRef<Anchor | null>(null);
  const prepends = useRef(history?.prependCount ?? 0);
  useLayoutEffect(() => () => { request.current?.abort(); }, []);

  function load(viewport: HTMLElement, manual: boolean): boolean {
    if (!history?.hasOlder || history.loading || request.current !== null ||
        (!manual && (history.failed || viewport.scrollTop > 120))) return false;
    const controller = new AbortController();
    request.current = controller;
    anchor.current = visibleAnchor(viewport);
    void history.load(controller.signal).finally(() => {
      if (request.current === controller) request.current = null;
    });
    return true;
  }

  function remember(viewport: HTMLElement): void {
    if (request.current !== null) anchor.current = visibleAnchor(viewport);
  }

  function restore(viewport: HTMLElement, keepPosition: boolean): boolean {
    const next = history?.prependCount ?? 0;
    const changed = next > prepends.current;
    prepends.current = next;
    if (!changed) return false;
    const before = anchor.current;
    anchor.current = null;
    if (keepPosition && before) {
      const row = viewport.querySelector<HTMLElement>(`[data-transcript-row-id="${CSS.escape(before.id)}"]`);
      if (row) viewport.scrollTop += row.getBoundingClientRect().top - viewport.getBoundingClientRect().top - before.offset;
    }
    return true;
  }

  return { load, remember, restore };
}

export function OlderHistoryControl({ history, onLoad }: {
  readonly history: OlderTranscriptHistory;
  readonly onLoad: () => void;
}) {
  return <div className="transcriptViewport__history">
    <button type="button" className="target-size" aria-disabled={history.loading} aria-live="polite" onClick={onLoad}>
      {history.loading ? 'Loading older messages…' : history.failed ? 'Retry loading older messages' : 'Load older messages'}
    </button>
  </div>;
}
