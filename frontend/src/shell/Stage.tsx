import { isBrowserView } from '../bridge/browserRuntime';
import { useEffect, useRef, type ReactElement, type ReactNode } from 'react';
import type { AlertBadgeObservation } from '../bridge/generated/alerts.gen';
import { StageTabBar, stagePanelDomId, stageTabDomId } from './StageTabBar';
import type { StageTab, SurfaceTab } from './StageTabBar';
import { useStageRect } from './useStageRect';
import { closeNeedsBrowserSurface } from './startupPanel';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { BrowserSurface } from '../browser/BrowserSurface';
import type { BrowserControlApi } from '../browser/browserControl';
import type { BrowserAnswerState, BrowserAskTarget } from '../browser/useBrowserAnswer';
import { SurfaceErrorBoundary } from './SurfaceErrorBoundary';
import '../shell/a11y.css';
import './Stage.css';

export type { StageTab, SurfaceTab } from './StageTabBar';

/**
 * Compact layout: Chat joins the strip as a peer
 * tab and its surface renders in the stage's own tabpanel. The shell owns
 * the node; the Stage only mounts it while the Chat tab is selected.
 */
export interface StageChatTab {
  readonly selected: boolean;
  readonly onSelect: () => void;
  readonly surface: ReactNode;
}

export interface StageProps {
  readonly density?: 'aaa' | 'compact';
  /** Controlled selection, shared with the tab bar. */
  stageTab: StageTab;
  onSelect: (tab: StageTab) => void;
  /** Present only in the compact shell; also switches the bar to its compact variant. */
  chatTab?: StageChatTab;
  /**
   * Shell-owned banner slot between the tab bar and the surface â€” the
   * compact holds banner mounts here so it survives a tab change where a
   * panel would not.
   */
  banner?: ReactNode;
  /** Reports the tab bar's natural width for the measured collapse point. */
  onTabBarNaturalWidth?: (px: number) => void;
  /** Board-only controls live in the stage strip, beside the surface tabs. */
  toolbar?: ReactNode;
  /** Alerts badge for the Board tab in the compact strip. */
  boardBadge?: AlertBadgeObservation;
  browser: BrowserControlApi;
  browserAsk?: (prompt: string, observedURL: string, conversationId?: string) => string | null;
  browserAskTargets?: readonly BrowserAskTarget[];
  browserAskTargetId?: string | null;
  browserAnswer?: BrowserAnswerState | null;
  /** Command jobs operator surface. It queries independently of chat readiness. */
  jobs?: ReactNode;
  /** The Artifacts library and viewer; mounted only while its tab is the open surface. */
  artifacts?: ReactNode;
  /** New text artifacts that arrived while another surface was in front. */
  artifactsBadge?: number;
  board?: ReactNode;
  teams?: ReactNode;
  /** The in-app manual; mounted only while Help is the open surface. */
  help?: ReactNode;
  /** A local Markdown document opened from a link, with its name; mounted only while it is the open surface. */
  openDocument?: { readonly name: string; readonly view: ReactNode } | null;
  boardProbeGeneration?: number;
  /**
   * Admin slot: the caller mounts the DiagnosticView (or any future
   * admin surface) here. Only rendered while `stageTab === 'admin'`.
   */
  children?: ReactNode;
}

/**
 * Copy policy: state only what is observably true â€”
 * that this build does not carry the surface â€” and make no claim about
 * timing ("coming soon") or capability.
 */
function panelClassName(active: SurfaceTab): string {
  switch (active) {
    case 'chat': return 'stage__panel stage__panel--chat';
    case 'admin': return 'stage__panel stage__panel--admin';
    case 'jobs': return 'stage__panel stage__panel--jobs';
    case 'artifacts': return 'stage__panel stage__panel--control-plane stage__panel--artifacts';
    case 'help': case 'document': return 'stage__panel stage__panel--help';
    case 'browser': return 'stage__panel stage__panel--browser';
    default: return 'stage__panel stage__panel--control-plane';
  }
}

/**
 * Stage â€” the right-hand pane of the wide shell and the whole content region
 * of the compact shell. The shell supplies the
 * shared Board, Jobs and Teams projection and retained command jobs.
 */
export function Stage({
  density,
  stageTab,
  onSelect,
  chatTab,
  banner,
  onTabBarNaturalWidth,
  toolbar,
  boardBadge,
  browser,
  browserAsk,
  browserAskTargets,
  browserAskTargetId,
  browserAnswer,
  jobs,
  artifacts,
  artifactsBadge,
  board,
  teams,
  help,
  openDocument,
  boardProbeGeneration,
  children,
}: StageProps): ReactElement {
  const active: SurfaceTab = chatTab?.selected === true ? 'chat' : stageTab;
  const { hostRef, attachedNote } = useStageRect();
  const shownCloseAttempt = useRef<string | null>(null);
  const closeAttempt = browser.state.close?.attempt ?? null;
  const closeNeedsPerson = closeNeedsBrowserSurface(browser.state.close, browser.state.js_dialogs?.length ?? 0);
  useEffect(() => {
    if (isBrowserView()) return;
    if (closeAttempt === null) { shownCloseAttempt.current = null; return; }
    // A host quit that is only closing or saving is the host working: it must not move the person's
    // selection or the layout saved with it (the 21:50 quit saved the Browser stage and the next boot opened on it).
    // Only a blocked close (waits for "Retry closing") or a page dialog the quit is holding open needs the browser surface in front.
    if (!closeNeedsPerson) return;
    if (shownCloseAttempt.current === closeAttempt) return;
    shownCloseAttempt.current = closeAttempt;
    reportActiveUIEvent({ level: 'info', event: 'shell.stage.select', surface: 'shell', cause: 'browser_close_blocked',
      fields: { stage_tab: 'browser', close_attempt: closeAttempt, close_phase: browser.state.close?.phase ?? '' } });
    onSelect('browser');
  }, [closeAttempt, closeNeedsPerson, onSelect]);

  return (
    <section className="stage" data-focus-zone="stage">
      <StageTabBar
        density={density}
        stageTab={stageTab}
        onSelect={onSelect}
        chatTab={chatTab === undefined ? undefined : { selected: chatTab.selected, onSelect: chatTab.onSelect }}
        variant={chatTab === undefined ? 'stage' : 'surface'}
        onNaturalWidth={onTabBarNaturalWidth}
        boardBadge={boardBadge}
        artifactsBadge={artifactsBadge}
	        toolbar={active === 'board' ? toolbar : undefined}
      />
      {banner}
      <div className="stage__body">
        <div
          id={stagePanelDomId(active)}
          role="tabpanel"
          aria-labelledby={active === 'help' || active === 'document' ? undefined : stageTabDomId(active)}
          aria-label={active === 'help' ? 'Help' : active === 'document' ? openDocument?.name ?? 'Document' : undefined}
          // SkipLinks' "Skip to stage" targets
          // [data-stage-content], which its doc assigns to the stage's own
          // content region; no landed leaf rendered it, so the link no-oped.
          data-stage-content=""
          tabIndex={-1}
          className={panelClassName(active)}
        >
          <div className="stage__retained-panel" hidden={active !== 'board'}><SurfaceErrorBoundary surface="board" probeGeneration={boardProbeGeneration}>{board ?? (active === 'board' ? <p className="stage__empty-copy">Board unavailable.</p> : null)}</SurfaceErrorBoundary></div>
          {active === 'chat' ? (
            chatTab?.surface ?? null
          ) : active === 'admin' ? (
            <SurfaceErrorBoundary key="admin" surface="admin">{children ?? null}</SurfaceErrorBoundary>
          ) : active === 'browser' && !isBrowserView() ? (
            <SurfaceErrorBoundary key="browser" surface="browser">
              <BrowserSurface hostRef={hostRef} attachedNote={attachedNote} browser={browser} onAsk={browserAsk} answer={browserAnswer} askTargets={browserAskTargets} askTargetId={browserAskTargetId} />
            </SurfaceErrorBoundary>
          ) : active === 'help' ? (
            <SurfaceErrorBoundary key="help" surface="help">{help ?? <p className="stage__empty-copy">Help unavailable.</p>}</SurfaceErrorBoundary>
          ) : active === 'document' ? (
            <SurfaceErrorBoundary key="document" surface="document">{openDocument?.view ?? <p className="stage__empty-copy">No document is open. Click a link to a Markdown file in chat to open one.</p>}</SurfaceErrorBoundary>
          ) : active === 'jobs' ? (
            <SurfaceErrorBoundary key="jobs" surface="jobs">{jobs ?? <p className="stage__empty-copy">Jobs surface unavailable.</p>}</SurfaceErrorBoundary>
          ) : active === 'artifacts' ? (
            <SurfaceErrorBoundary key="artifacts" surface="artifacts">{artifacts ?? <p className="stage__empty-copy">Artifacts unavailable.</p>}</SurfaceErrorBoundary>
          ) : (
            active === 'board' ? null : <SurfaceErrorBoundary key="teams" surface="teams">{teams ?? <p className="stage__empty-copy">Teams unavailable.</p>}</SurfaceErrorBoundary>
          )}
        </div>
      </div>
    </section>
  );
}

export default Stage;
