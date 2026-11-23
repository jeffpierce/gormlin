import { useEffect, useRef } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import { isBrowserView } from '../bridge/browserRuntime';
import { msSinceReady } from './attachTimeline';
import { useStartupPanelEvent } from './useStartupPanelEvent';
import { createFirstPaintEmitter, firstPaintEvent, firstPaintVerdict, type FirstPaintInput } from './chatFirstPaint';

type ChatHost = Pick<HostClient, 'uiEvent'>;

// One emitter for the page: the surface may remount, the host is told once per page load.
const pageEmitter = createFirstPaintEmitter({
  frame: (run) => { const id = requestAnimationFrame(() => run()); return () => cancelAnimationFrame(id); },
  timer: (run, ms) => { const id = window.setTimeout(run, ms); return () => window.clearTimeout(id); },
});

/**
 * Tells the host the chat has painted: after the active conversation's transcript is committed and a frame is
 * drawn (or, when it cannot be read, with outcome failed and the cause). Mounted by the component that draws the chat.
 */
export function useChatFirstPaint(client: ChatHost, ready: HostReady | null, input: FirstPaintInput): void {
  useStartupPanelEvent(client, ready);
  const verdict = firstPaintVerdict(input);
  const latest = useRef({ client, ready, verdict });
  latest.current = { client, ready, verdict };
  // Rows can grow while the frame is pending; the key leaves them out so a streaming chat does not restart the wait.
  const key = verdict === null || ready === null ? '' : `${verdict.outcome}|${verdict.conversationId ?? ''}|${verdict.cause}`;
  useEffect(() => {
    if (key === '') return undefined;
    pageEmitter.arm(latest.current.verdict!, (report) => {
      const now = latest.current;
      const event = firstPaintEvent({ ...report, verdict: now.verdict ?? report.verdict }, msSinceReady(now.ready),
        isBrowserView() ? 'browser_view' : 'desktop', performance.now());
      const dropped = (error: unknown) => console.warn('chat.first_paint.emit_failed', error instanceof Error ? error.message : 'unknown',
        'effect: host not told the chat painted; it releases the browser on its own timeout');
      try { void now.client.uiEvent(event).catch(dropped); } catch (error) { dropped(error); }
    });
    return () => pageEmitter.disarm();
  }, [key]);
}
