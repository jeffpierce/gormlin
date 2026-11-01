// Browser panel host-rect + attached-state hook. Owns a callback ref for the
// panel's host div: posts gormlin.stage.rect.v1 on mount, host-box resize,
// and a tab switch away from Browser (a synchronous final visible:false post
// as the div unmounts — React removes it rather than resizing it to zero, so
// there is no resize event to carry that transition), each post debounced to
// one animation frame except that final unmount post, which must be
// synchronous because there is no later frame in which the node still
// exists. Also tracks gormlin.browser.state.v1 into an honest live-region
// note for the panel (Stage.tsx renders it as a visually-hidden polite
// region beside the host div, matching Announcer.tsx's live-region pattern).
//
// Posts through bridge/client.ts's `sendRaw` (client.ts:62 declares it on
// HostClient; client.ts:258 defines it as a fire-and-forget send with no
// correlated reply — exactly an outbound event/no-reply shape, unlike
// `send`/`cancel`/`diagnostic`/`loadTranscript` which all await a correlated
// reply). HostClient exposes no generic inbound subscription for an
// arbitrary schema (only `subscribeErrors`, gated to gormlin.bridge.error.v1
// replies — client.ts:186's `if (inbound.schema_version === Schema.BridgeError)`
// gate), so this hook supplies its own transport instance to createHostClient
// via its `transport` option (client.ts's HostClientOptions) and also
// subscribes that same transport directly for gormlin.browser.state.v1.
// Creating the client eagerly during render (not inside an effect) means it is
// already available the moment the host div's callback ref first fires.

import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createHostClient } from '../bridge/client';
import { createTransport } from '../bridge/transport';
import { Schema, type BrowserStatePayload, type StageRectPayload } from '../bridge/schemas';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { browserModalVisible, browserOverlayElements, browserOverlayRects } from './browserOverlayRects';

export interface UseStageRectResult {
  /** Callback ref for the browser host div; attach/detach drives the posts. */
  readonly hostRef: (node: HTMLDivElement | null) => void;
  /** Text for the visually-hidden polite live region; '' until an event arrives — nothing claimed before it is observed. */
  readonly attachedNote: string;
}

function isBrowserStatePayload(value: unknown): value is BrowserStatePayload {
  return typeof value === 'object' && value !== null
    && typeof (value as { attached?: unknown }).attached === 'boolean';
}

function noteFor(payload: BrowserStatePayload): string {
  if (payload.attached) return 'Browser engine attached';
  const reason = payload.reason ?? payload.title ?? payload.url;
  return reason ? `Browser engine not attached: ${reason}` : 'Browser engine not attached';
}

function correlationId(): string {
  return typeof globalThis.crypto?.randomUUID === 'function'
    ? globalThis.crypto.randomUUID()
    : `stage-rect-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

export function useStageRect(): UseStageRectResult {
  const transport = useMemo(() => createTransport(), []);
  const client = useMemo(() => createHostClient({ transport }), [transport]);
  const [attachedNote, setAttachedNote] = useState('');
  const nodeRef = useRef<HTMLDivElement | null>(null);
  const observerRef = useRef<ResizeObserver | null>(null);
  const frameRef = useRef<number | null>(null);
  const lastPostedRef = useRef('');
  const projection = useRef<{ epoch: string; zoom: number }>();

  useEffect(() => transport.subscribe((env) => {
    if (env.schema_version !== Schema.BrowserState) return;
    if (!isBrowserStatePayload(env.payload)) return;
    setAttachedNote(noteFor(env.payload));
  }), [transport]);

  const postRect = useCallback((visible: boolean, reason: string) => {
    const node = nodeRef.current;
    const rect = node ? node.getBoundingClientRect() : { left: 0, top: 0, width: 0, height: 0 };
    const modalCovered = browserModalVisible();
    const payload: StageRectPayload = {
      panel: 'browser', x: rect.left, y: rect.top, w: rect.width, h: rect.height,
      dpr: window.devicePixelRatio,
      visible: visible && !modalCovered && node !== null && rect.width > 0 && rect.height > 0,
      occlusions: node ? browserOverlayRects(rect) : [],
      projection_epoch: projection.current?.epoch,
      projection_zoom: projection.current?.zoom,
    };
    const signature = JSON.stringify(payload);
    if (lastPostedRef.current === signature) return;
    lastPostedRef.current = signature;
    recordDiagnosticMetadata('browser.stage-rect', {
      visible: payload.visible, mounted: node !== null, width: rect.width, height: rect.height,
      occlusion_count: payload.occlusions?.length ?? 0, modal_covered: modalCovered, reason,
    });
    void client.sendRaw({ kind: 'event', schema_version: Schema.StageRect, correlation_id: correlationId(), payload }).catch((error: unknown) => {
      if (lastPostedRef.current === signature) lastPostedRef.current = '';
      recordDiagnosticMetadata('browser.stage-rect.send-failed', {
        visible: payload.visible, mounted: node !== null, reason,
        error_code: error !== null && typeof error === 'object' && 'code' in error && typeof error.code === 'string' ? error.code : 'not_reported',
      });
    });
  }, [client]);

  const clearFrame = useCallback(() => {
    if (frameRef.current !== null) {
      cancelAnimationFrame(frameRef.current);
      frameRef.current = null;
    }
  }, []);

  const scheduleRect = useCallback((visible: boolean, reason: string) => {
    clearFrame();
    frameRef.current = requestAnimationFrame(() => {
      frameRef.current = null;
      postRect(visible, reason);
    });
  }, [clearFrame, postRect]);

  const hostRef = useCallback((node: HTMLDivElement | null) => {
    observerRef.current?.disconnect();
    observerRef.current = null;
    clearFrame();
    nodeRef.current = node;
    if (node) {
      // Mount, or a tab change back onto Browser: debounced post, visible.
      scheduleRect(true, 'mount');
      if (typeof ResizeObserver !== 'undefined') {
        const observer = new ResizeObserver(() => scheduleRect(true, 'resize'));
        observer.observe(node);
        observerRef.current = observer;
      }
    } else {
      // Tab change away from Browser: the node is already gone, so there is
      // no later frame to debounce into — post the final state immediately.
      postRect(false, 'unmount');
    }
  }, [clearFrame, scheduleRect, postRect]);

  // Native child windows paint above shell HTML. Keep the page visible and
  // subtract only actual popup border boxes from its native window region.
  // Modal backdrops retain their separate full-surface visibility behavior.
  useEffect(() => {
    if (typeof document === 'undefined' || typeof MutationObserver === 'undefined') return;
    const observed = new Set<HTMLElement>();
    const resizeObserver = typeof ResizeObserver === 'undefined' ? null
      : new ResizeObserver(() => scheduleRect(true, 'popup-resize'));
    const syncOverlays = () => {
      const current = new Set(browserOverlayElements());
      for (const element of observed) if (!current.has(element)) { resizeObserver?.unobserve(element); observed.delete(element); }
      for (const element of current) if (!observed.has(element)) { resizeObserver?.observe(element); observed.add(element); }
      clearFrame();
      postRect(true, 'popup-change');
    };
    const positionChanged = () => scheduleRect(true, 'viewport-change');
    // Host requests this after unavailable/changed actual CEF shell zoom or
    // a failed geometry allocation. Re-read DOM; never replay stale boxes.
    const remeasure = (event: Event) => {
      if (event instanceof CustomEvent && typeof event.detail?.epoch === 'string'
        && typeof event.detail?.zoom === 'number' && Number.isFinite(event.detail.zoom) && event.detail.zoom > 0) {
        projection.current = { epoch: event.detail.epoch, zoom: event.detail.zoom };
      }
      lastPostedRef.current = '';
      scheduleRect(nodeRef.current !== null, 'native-remeasure');
    };
    const observer = new MutationObserver(syncOverlays);
    observer.observe(document.body, { childList: true, subtree: true, attributes: true,
      attributeFilter: ['open', 'role', 'aria-modal', 'hidden', 'class', 'style',
        'data-browser-overlay', 'data-browser-overlay-rect', 'data-modal-backdrop'] });
    document.addEventListener('scroll', positionChanged, true);
    window.addEventListener('resize', positionChanged);
    window.addEventListener('gormlin:stage-remeasure', remeasure);
    syncOverlays();
    return () => {
      observer.disconnect(); resizeObserver?.disconnect();
      document.removeEventListener('scroll', positionChanged, true);
      window.removeEventListener('resize', positionChanged);
      window.removeEventListener('gormlin:stage-remeasure', remeasure);
    };
  }, [clearFrame, postRect, scheduleRect]);

  useEffect(() => () => { observerRef.current?.disconnect(); clearFrame(); }, [clearFrame]);

  return { hostRef, attachedNote };
}

export default useStageRect;
