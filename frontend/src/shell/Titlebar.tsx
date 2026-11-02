// Product-owned titlebar for the frameless Windows CEF Views window. AppKit
// supplies the native titlebar and window controls on macOS.
//
// Wire: gormlin.window.control.v1 (frontend/src/bridge/schemas.ts,
// internal/bridge/route_windowcontrol.go). bridge/client.ts's HostClient
// has no generic command/reply helper for a schema it doesn't already know,
// so this file talks to the transport directly and correlates its own
// replies -- the same pattern useStageRect.ts uses for gormlin.stage.rect.v1
// / gormlin.browser.state.v1.
//
// The titlebar asks the window-control seam for its live state on mount, then
// uses the same observed-state reply path after each explicit window action.
import type { MouseEvent as ReactMouseEvent } from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createTransport } from '../bridge/transport';
import { Schema } from '../bridge/schemas';
import type { WindowControlAction, WindowObservedState } from '../bridge/generated/hostEvents.gen';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import '../primitives/target-size/target-size.css';
import './Titlebar.css';
import raccoon from '../assets/raccoon.svg';

/** The titlebar's state: what the host last observed (generated from Go), or still waiting. */
type ObservedState = 'pending' | WindowObservedState;
const OBSERVED_STATES: ReadonlySet<string> = new Set<WindowObservedState>(['normal', 'minimized', 'maximized', 'closed', 'hidden', 'failed', 'unavailable', 'unsupported']);

function correlationId(): string {
  return typeof globalThis.crypto?.randomUUID === 'function'
    ? globalThis.crypto.randomUUID()
    : `window-control-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function normalizeObserved(value: unknown): ObservedState | null {
  return typeof value === 'string' && OBSERVED_STATES.has(value) ? value as WindowObservedState : null;
}

function readObservedState(payload: unknown): ObservedState | null {
  if (typeof payload !== 'object' || payload === null) return null;
  const observed = (payload as { observed_state?: unknown }).observed_state;
  return typeof observed === 'string' ? normalizeObserved(observed) : null;
}

/** Two overlapping squares -- the restore-down glyph. Not in the static
 * mock (which only shows the single-square maximize glyph), so this is a
 * minimal same-stroke-style addition to give the toggled state its own
 * shape, per the "state is shape + colour + word" rule. */
function RestoreGlyph() {
  return (
    <svg width="11" height="11" viewBox="0 0 11 11" aria-hidden="true" focusable="false" fill="none" stroke="currentColor" strokeWidth="1">
      <rect x="2.5" y="0.5" width="8" height="8" />
      <rect x="0.5" y="2.5" width="8" height="8" fill="var(--color-shell-titlebar)" />
    </svg>
  );
}

export function Titlebar({ firstRun = false }: { readonly firstRun?: boolean }) {
  const transport = useMemo(() => createTransport(), []);
  const isMac = typeof navigator !== 'undefined' && navigator.platform.startsWith('Mac');
  const [state, setState] = useState<ObservedState>('pending');
  const pendingRef = useRef<Set<string>>(new Set());

  useEffect(() => transport.subscribe((env) => {
    if (env.schema_version !== Schema.WindowControl) return;
    const isReply = env.kind === 'reply';
    const observed = isReply ? readObservedState(env.payload) : null;
    const pending = isReply && observed !== null && pendingRef.current.delete(env.correlation_id);
    // Body-free receipt for the live seam: this distinguishes a missing page
    // delivery/correlation from a malformed observed-state payload without
    // putting transport details into the titlebar UI.
    recordDiagnosticMetadata('titlebar.window-control.reply', {
      kind: env.kind,
      correlation_id: env.correlation_id,
      matched: pending,
      observed_state: observed,
    });
    if (pending && observed !== null) setState(observed);
  }), [transport]);

  const sendAction = useCallback((action: WindowControlAction) => {
    const correlation_id = correlationId();
    pendingRef.current.add(correlation_id);
    const sent = transport.send({ kind: 'command', schema_version: Schema.WindowControl, correlation_id, payload: { action } });
    if (!sent.ok) pendingRef.current.delete(correlation_id);
    recordDiagnosticMetadata('titlebar.window-control.send', {
      correlation_id,
      action,
      sent: sent.ok,
    });
  }, [transport]);

  useEffect(() => {
    if (!isMac) sendAction('read-state');
  }, [isMac, sendAction]);

  const maximized = state === 'maximized';
  const maximizeLabel = maximized ? 'Restore' : 'Maximize';
  const handleMaximizeToggle = useCallback(() => {
    sendAction(maximized ? 'restore' : 'maximize');
  }, [sendAction, maximized]);

  const handleDragDoubleClick = useCallback((event: ReactMouseEvent<HTMLElement>) => {
    if ((event.target as HTMLElement).closest('.titlebar__controls') !== null) return;
    handleMaximizeToggle();
  }, [handleMaximizeToggle]);

  // The shell is a local CEF page. Its platform comes from Chromium on the
  // same host as the native Views window, so no second bridge route is needed.
  if (isMac) return null;

  return (
    <header
      className="titlebar"
      aria-label="Gormlin titlebar"
      onDoubleClick={handleDragDoubleClick}
    >
      <div className="titlebar__brand">
        {/* Geometry sourced from design/reference/gormlin-ui-redesign-2026-08-28/assets/raccoon.svg. */}
        <img className="titlebar__mark" src={raccoon} alt="" />
        <span className="titlebar__wordmark">Gormlin</span>
        {firstRun && <span className="titlebar__firstRun">· first run</span>}
      </div>
      <div className="titlebar__controls">
        <button
          type="button"
          className="titlebar__control target-size"
          aria-label="Minimize"
          onClick={() => sendAction('minimize')}
        >
          <span className="titlebar__glyph titlebar__glyph--minimize" aria-hidden="true">&#8212;</span>
        </button>
        <button
          type="button"
          className="titlebar__control target-size"
          aria-label={maximizeLabel}
          aria-pressed={maximized}
          onClick={handleMaximizeToggle}
        >
          {maximized
            ? <RestoreGlyph />
            : <span className="titlebar__glyph titlebar__glyph--maximize" aria-hidden="true">&#9633;</span>}
        </button>
        <button
          type="button"
          className="titlebar__control titlebar__control--close target-size"
          aria-label="Close"
          onClick={() => sendAction('close')}
        >
          <span className="titlebar__glyph titlebar__glyph--close" aria-hidden="true">&#10005;</span>
        </button>
      </div>
    </header>
  );
}

export default Titlebar;
