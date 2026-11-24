import { useEffect, useRef } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import { isBrowserView } from '../bridge/browserRuntime';
import { msSinceReady } from './attachTimeline';
import { useStartupPanelEvent } from './useStartupPanelEvent';
import { createFirstPaintEmitter, firstPaintEvent, firstPaintVerdict, type FirstPaintInput } from './chatFirstPaint';

type ChatHost = Pick<HostClient, 'uiEvent'>;

const newPaintEmitter = () => createFirstPaintEmitter({
  frame: (run) => { const id = requestAnimationFrame(() => run()); return () => cancelAnimationFrame(id); },
  timer: (run, ms) => { const id = window.setTimeout(run, ms); return () => window.clearTimeout(id); },
});
const desktopEmitter = newPaintEmitter();
let viewerPaint: { endpoint: string; emitter: ReturnType<typeof newPaintEmitter> } | undefined;

export function useChatFirstPaint(client: ChatHost, ready: HostReady | null, input: FirstPaintInput, attachmentEndpoint?: string): void {
  useStartupPanelEvent(client, ready);
  const isViewer = isBrowserView();
  const endpoint = ready?.endpoint?.endpoint_id;
  // A reconnect can briefly render the previous viewer's hydrated transcript.
  // Only a frame from the current connection's attachment counts.
  const verdict = isViewer && (!endpoint || endpoint !== attachmentEndpoint) ? null : firstPaintVerdict(input);
  const latest = useRef({ client, ready, endpoint, verdict });
  latest.current = { client, ready, endpoint, verdict };
  // Row growth must not restart a paint wait. A viewer's new endpoint must.
  const key = verdict === null || ready === null ? '' : `${verdict.outcome}|${verdict.conversationId ?? ''}|${verdict.cause}`;
  useEffect(() => {
    if (key === '') return undefined;
    let emitter = desktopEmitter;
    if (isViewer) {
      if (!endpoint) return undefined;
      if (viewerPaint?.endpoint !== endpoint) viewerPaint = { endpoint, emitter: newPaintEmitter() };
      emitter = viewerPaint.emitter;
    }
    emitter.arm(latest.current.verdict!, (report) => {
      const now = latest.current;
      if (isViewer && (now.endpoint !== endpoint || now.verdict === null)) return;
      const event = firstPaintEvent({ ...report, verdict: now.verdict ?? report.verdict }, msSinceReady(now.ready),
        isViewer ? 'browser_view' : 'desktop', performance.now());
      const dropped = (error: unknown) => console.warn('chat.first_paint.emit_failed', error instanceof Error ? error.message : 'unknown');
      try { void now.client.uiEvent(event).catch(dropped); } catch (error) { dropped(error); }
    });
    return () => emitter.disarm();
  }, [key, isViewer, endpoint]);
}
