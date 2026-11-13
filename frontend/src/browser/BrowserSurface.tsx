import { useEffect, useRef, useState, type CSSProperties, type ReactElement } from 'react';
import { StatusIndicator } from '../primitives/status-indicator';
import { stateFor } from '../state-vocab';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserControlApi } from './browserControl';
import { BrowserChrome } from './BrowserChrome';
import { takeWheelAvailable } from './browserOwnerActions';
import { BrowserJSDialog } from './BrowserJSDialog';
import { DefaultBrowserOffer } from './DefaultBrowserOffer';
import { sourceProgressText } from './browserSourceProgress';
import { useBrowserTrailLayout } from './useBrowserTrailLayout';
import { useDisplayDefaults } from '../shell/displayDefaults';
import type { BrowserAnswerState, BrowserAskTarget } from './useBrowserAnswer';
import './BrowserSurface.css';

const PRIME_AGENT_ID = 'agent:prime:main';

interface BrowserSurfaceProps {
  readonly hostRef: (node: HTMLDivElement | null) => void;
  readonly attachedNote: string;
  readonly browser: BrowserControlApi;
  readonly onAsk?: (prompt: string, observedURL: string, conversationId?: string) => string | null;
  readonly askTargets?: readonly BrowserAskTarget[];
  readonly askTargetId?: string | null;
  readonly answer?: BrowserAnswerState | null;
}

function ownerIndicator(state: BrowserControlApi['state']['input_owner']['state']) {
  if (state === 'agent') return stateFor('running');
  if (state === 'transition') return stateFor('pending');
  if (state === 'unavailable') return stateFor('unavailable');
  return stateFor('healthy');
}

export function BrowserSurface({ hostRef, attachedNote, browser, onAsk, answer, askTargets, askTargetId }: BrowserSurfaceProps): ReactElement {
  const { state, error, control } = browser;
  const [draft, setDraft] = useState('');
  const editingRef = useRef(false);
  const [busyActions, setBusyActions] = useState<ReadonlySet<BrowserControlAction>>(new Set());
  const displayDefaults = useDisplayDefaults();
  const trail = useBrowserTrailLayout(displayDefaults.browserSidebarCollapsedByDefault ?? undefined, displayDefaults.browserSidebarWidth);
  const owner = state.input_owner;
  const answerSelected = answer?.activeAnswerId !== null && answer?.activeAnswerId !== undefined;
  const agentOwned = owner.state === 'agent';
  const transition = owner.state === 'transition';
  const navigationDisabled = !state.attached || state.target_id === null || state.generation === null || owner.state !== 'human';

  useEffect(() => {
    if (!editingRef.current && state.url !== undefined) setDraft(state.url);
  }, [state.url]);

  const invoke = (action: BrowserControlAction, url?: string, options?: BrowserControlOptions): void => {
    setBusyActions((previous) => new Set(previous).add(action));
    void control(action, url, options).catch(() => undefined).finally(() => setBusyActions((previous) => {
      const next = new Set(previous); next.delete(action); return next;
    }));
  };

  const unavailable = !state.attached || state.target_id === null || state.generation === null;
  const navigationBusy = busyActions.has('navigate') || busyActions.has('home') || busyActions.has('back') || busyActions.has('forward') || busyActions.has('reload') || busyActions.has('stop');
  const ownerBusy = (action: BrowserControlAction) => busyActions.has(action);
  const requestNotice = state.navigation === null || state.navigation.outcome === 'issued' ? ''
    : state.navigation.outcome === 'effect_interrupted'
      ? `${state.navigation.action === 'stop' ? 'Stop' : 'Navigation'} effect was interrupted before its result was observed.`
      : `${state.navigation.action === 'stop' ? 'Stop' : 'Navigation'} request rejected.`;
  const statusText = error || (answerSelected ? '' : state.error || requestNotice || (unavailable ? (state.reason ?? 'Browser host unavailable') : ''));
  // Loading is announced, never laid out: a row that comes and goes with the page's loading state resizes the page each time.
  const loadingAnnouncement = !answerSelected && state.loading ? 'Loading…' : '';
  const ownerLabel = owner.state === 'human' ? 'Human controls input'
    : owner.state === 'agent' ? 'Agent controls input'
      : owner.state === 'transition' ? 'Input ownership changing'
        : 'Browser input unavailable';
  // The owner arrives as a standing-agent id, which is not a name: the prime is named, any other agent is "An agent".
  const ownerAgentId = owner.owner?.standing_agent_id;
  const browsingLabel = ownerAgentId === PRIME_AGENT_ID ? 'prime is browsing' : 'An agent is browsing';
  // The host attributes each observed read to its operation and target. Progress
  // belongs to the displayed target and to the operation the banner names (its
  // owner) only: a page read acquires no lease, so it never opens the banner or
  // restates owner state (browser-ownership.v1.md: owner state, not tool
  // activity, drives UI).
  const observedProgress = state.source_progress ?? null;
  const progress = observedProgress !== null && observedProgress.target_id === state.target_id
    && observedProgress.generation === state.generation
    && observedProgress.operation_id === owner.owner?.operation_id ? observedProgress : null;
  const ownerVisible = owner.state !== 'human' || !owner.auto_acquire || owner.effect_unobserved || owner.resumable || owner.previous_owner !== null;
  // Wire-driven, not gated to owner.state === 'human': a displaced operation can
  // stay resumable while a different acquisition currently owns input, and
  // "Watch it work" must co-present with "Take the wheel" in that case (mock:
  // Redesign-C2-MissionControl.dc.html Browser section, both shown together
  // while an agent is browsing) rather than being mutually exclusive with it.
  const resumable = owner.resumable && owner.previous_owner?.operation_id !== undefined;
  const takeoverAvailable = takeWheelAvailable(state);
  const stopAvailable = (agentOwned || transition) && owner.owner !== null;
  // Why a page dialog cannot be answered here, by cause; Take the wheel is named only when the banner offers it.
  const takeWheel = takeoverAvailable ? ' Take the wheel to answer this yourself.' : '';
  const dialogLock = !navigationDisabled ? ''
    : unavailable ? 'The browser is not attached, so this dialog cannot be answered here.'
      : agentOwned ? `The agent controls input.${takeWheel}`
        : transition ? `Input ownership is changing.${takeWheel || ' You can answer once it settles.'}`
          : `Browser input is unavailable.${takeWheel}`;

  const surfaceStyle = { '--browser-trail-width': trail.collapsed ? '0px' : `${trail.width}px` } as CSSProperties;
  return (
    <div ref={trail.surfaceRef} style={surfaceStyle} className={`browser-surface${answerSelected ? ' browser-surface--answer-selected' : ''}`}>
      <BrowserChrome
        state={state}
        searchURLPrefix={displayDefaults.browserSearchURLPrefix}
        draft={draft}
        onDraftChange={setDraft}
        onEditingChange={(editing) => { editingRef.current = editing; }}
        onSubmit={(event) => { event.preventDefault(); const url = draft.trim(); if (url !== '' && !navigationDisabled) invoke('navigate', url); }}
        onAction={(action, url, options) => invoke(action, url, options)}
        onAsk={onAsk}
        askTargets={askTargets}
        askTargetId={askTargetId}
        answer={answer}
        trailCollapsed={trail.collapsed}
        trailWidth={trail.width}
        trailMaxWidth={trail.maxWidth}
        onToggleTrail={() => trail.setCollapsed(!trail.collapsed)}
        onTrailWidthChange={trail.setWidth}
        onTrailWidthCommit={trail.commitWidth}
        navigationDisabled={navigationDisabled}
        navigationBusy={navigationBusy}
        busyActions={busyActions}
      />
      <DefaultBrowserOffer />
      {ownerVisible && <section className={`browser-surface__owner browser-surface__owner--${owner.state}`} aria-label="Browser input ownership">
        {agentOwned
          ? <span className="browser-surface__owner-dot" aria-hidden="true" />
          : <StatusIndicator state={ownerIndicator(owner.state)} />}
        <span className="browser-surface__owner-copy">
          <strong>{agentOwned && ownerAgentId ? browsingLabel : ownerLabel}</strong>
          {progress !== null && <span className="browser-surface__owner-progress">
            <span className="browser-surface__owner-progress-text">{sourceProgressText(progress)}</span>
          </span>}
          {owner.effect_unobserved && <span className="browser-surface__owner-uncertain" role="status">Earlier browser actions may still finish.</span>}
        </span>
        <span className="browser-surface__owner-actions">
          {takeoverAvailable && <button type="button" className="browser-surface__owner-button browser-surface__owner-button--primary" disabled={ownerBusy('take_wheel')} onClick={() => invoke('take_wheel')}>Take the wheel</button>}
          {resumable && <button type="button" className="browser-surface__owner-button" disabled={ownerBusy('resume_agent')} onClick={() => invoke('resume_agent')}>Watch it work</button>}
          {stopAvailable && <button type="button" className="browser-surface__owner-button" disabled={ownerBusy('stop_agent')} onClick={() => invoke('stop_agent')}>Stop agent</button>}
          {owner.state === 'human' && !owner.auto_acquire && <button type="button" className="browser-surface__owner-button" disabled={ownerBusy('allow_agent')} onClick={() => invoke('allow_agent')}>Allow agent</button>}
        </span>
      </section>}
      <span className="browser-surface__loading-announcement" role="status" aria-live="polite">{loadingAnnouncement}</span>
      {statusText !== '' && (
        <div className="browser-surface__status" role={error !== '' || state.error !== undefined ? 'alert' : 'status'} aria-live="polite">
          {statusText}
        </div>
      )}
      <BrowserJSDialog dialogs={state.js_dialogs ?? []} tabs={state.tabs} activeTabId={state.active_tab_id} lockedReason={dialogLock} onAction={(action, url, options) => invoke(action, url, options)} />
      <div ref={hostRef} data-browser-host role="region" aria-label="Browser page" className="stage__browser-host browser-surface__host" />
      <span className="gormlin-visually-hidden" aria-live="polite">{attachedNote}</span>
    </div>
  );
}

export default BrowserSurface;
