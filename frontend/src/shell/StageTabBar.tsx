import { isBrowserView } from '../bridge/browserRuntime';
import type { ReactElement, ReactNode } from 'react';
import { useEffect, useRef } from 'react';
import type { AlertBadgeObservation } from '../bridge/generated/alerts.gen';
import { useRovingTabIndex } from '../primitives/focus';
import { TEAMS_UI_RELEASED } from './releaseFeatures';
import '../primitives/target-size/target-size.css';
import { StageTabBadge, artifactsBadgeText, boardBadgeText } from './StageTabBadge';
import './Stage.css';

/**
 * The five stage surfaces of the shell.
 * Admin is a permanent stage
 * tab in the current shell contract; the older conditional/closable Admin
 * treatment is superseded by the project lead's current UI instruction.
 */
export type StageTab = 'board' | 'jobs' | 'browser' | 'artifacts' | 'teams' | 'admin' | 'help' | 'document';

/**
 * Compact layout: below the measured collapse point the split is
 * gone and Chat joins the strip as a peer surface tab.
 */
export type SurfaceTab = StageTab | 'chat';

export interface StageTabBarProps {
  readonly density?: 'aaa' | 'compact';
  /** Controlled selection â€” the shell owns which surface is mounted. */
  stageTab: StageTab;
  onSelect: (tab: StageTab) => void;
  /**
   * Compact shell only: prepend Chat as a peer tab. When present and
   * selected, no stage tab is selected â€” Chat owns the surface.
   */
  chatTab?: { readonly selected: boolean; readonly onSelect: () => void };
  /**
   * 'stage' â€” the wide shell's 42px pill bar.
   * 'surface' â€” the compact layout's 38px underline bar.
   */
  variant?: 'stage' | 'surface';
  /**
   * Reports the bar's natural width (max-content tabs + bar padding) so the
   * shell can place the split's collapse point at a measured value instead
   * of a hardcoded frame width (useShellMode.ts).
   */
  onNaturalWidth?: (px: number) => void;
  toolbar?: ReactNode;
  /** Compact (surface) strip only: the alerts badge, shown on the Board tab so a parked ceiling or hold is visible from Chat. */
  boardBadge?: AlertBadgeObservation;
  /** Text artifacts that arrived while another surface was in front; shown on the Artifacts tab until it is opened. */
  artifactsBadge?: number;
}

// Keep Admin in the roving sequence at every width. Removing it from the
// order while another surface is selected made the permanent destination
// disappear from keyboard and compact navigation.
const TAB_ORDER: readonly StageTab[] = ['board', 'browser', 'jobs', 'artifacts', ...(TEAMS_UI_RELEASED ? ['teams' as const] : []), 'admin'];

const TAB_LABEL: Record<SurfaceTab, string> = {
  chat: 'Chat',
  board: 'Board',
  jobs: 'Jobs',
  browser: 'Browser',
  artifacts: 'Artifacts',
  teams: 'Teams',
  admin: 'Admin',
  help: 'Help',
  document: 'Document',
};

/** Fixed ids: exactly one Stage mounts per shell, so no collision risk. */
export function stageTabDomId(tab: SurfaceTab): string {
  return `stage-tab-${tab}`;
}
export function stagePanelDomId(tab: SurfaceTab): string {
  return `stage-panel-${tab}`;
}

/* Hand-drawn: no shared icon module exists yet, and nav/tab-bar glyphs are
 * drawn inline. The chat bubble is the surface strip's own glyph. */
const ICONS: Record<SurfaceTab, ReactElement> = {
  chat: (
    <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth={1.3} aria-hidden="true">
      <path d="M2.6 7.4c0-2.5 2.4-4.4 5.4-4.4s5.4 1.9 5.4 4.4-2.4 4.4-5.4 4.4c-.7 0-1.4-.1-2-.2l-2.7 1.3.7-2.2a4 4 0 01-1.4-3.3z" />
    </svg>
  ),
  board: (
    <svg width="15" height="15" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth={1.6} aria-hidden="true">
      <rect x="2.6" y="3.4" width="12.8" height="3.2" rx="1" />
      <rect x="2.6" y="8.4" width="12.8" height="3.2" rx="1" />
      <rect x="2.6" y="13.4" width="7" height="1.6" rx="0.8" />
    </svg>
  ),
  jobs: (
    <svg width="15" height="15" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth={1.6} aria-hidden="true">
      <circle cx="4.4" cy="10" r="2.1" />
      <circle cx="15.4" cy="5" r="2.1" />
      <circle cx="15.4" cy="15" r="2.1" />
      <path d="M6.4 9.1l7-3.3M6.4 10.9l7 3.3" />
    </svg>
  ),
  browser: (
    <svg width="15" height="15" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth={1.6} aria-hidden="true">
      <circle cx="9" cy="9" r="7.7" />
      <ellipse cx="9" cy="9" rx="3.2" ry="7.7" />
      <line x1="1.3" y1="9" x2="16.7" y2="9" />
    </svg>
  ),
  artifacts: (
    <svg width="15" height="15" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth={1.5} aria-hidden="true">
      <rect x="3" y="3.2" width="14" height="13.6" rx="1.8" />
      <path d="M3 7.6h14M7.4 7.6v9.2" />
    </svg>
  ),
  teams: (
    <svg width="15" height="15" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth={1.6} aria-hidden="true">
      <circle cx="7.4" cy="7" r="2.5" />
      <circle cx="14" cy="8.2" r="2" />
      <path d="M2.8 16c0-2.5 2-4.2 4.6-4.2s4.6 1.7 4.6 4.2M13 11.9c2.3.1 4 1.6 4 3.9" />
    </svg>
  ),
  admin: (
    <svg width="15" height="15" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth={1.5} aria-hidden="true">
      <circle cx="10" cy="10" r="2.8" />
      <path d="M10 2.2v2.4M10 15.4v2.4M2.2 10h2.4M15.4 10h2.4M4.5 4.5l1.7 1.7M13.8 13.8l1.7 1.7M15.5 4.5l-1.7 1.7M6.2 13.8l-1.7 1.7" />
    </svg>
  ),
  help: (
    <svg width="15" height="15" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth={1.5} aria-hidden="true">
      <circle cx="10" cy="10" r="7.7" />
      <path d="M7.7 7.9c0-1.4 1-2.3 2.4-2.3s2.3.9 2.3 2.1c0 1.7-2.3 1.8-2.3 3.4M10.1 14.1v.2" />
    </svg>
  ),
  document: (
    <svg width="15" height="15" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth={1.5} aria-hidden="true">
      <path d="M5 2.5h6.5L15 6v11.5H5zM11.5 2.5V6H15M7.5 10h5M7.5 13h5" />
    </svg>
  ),
};

/**
 * The stage tab bar and focus-zone-3 entry point (`[data-stage-tabs]`).
 *
 * Roving tabindex per WAI-ARIA APG tabs: arrow keys move the single tab
 * stop; Enter/Space activate (manual activation), Home/End jump to the
 * first/last tab, Enter/Space also activate. Each tab is drawn at its design
 * height (30px pill in the stage variant, 38px underline cell in the surface
 * variant) and extended to a 44px hit area and focus ring by the shared
 * `target-size` primitive per the target-size audit
 * â€” the ring wraps the 44px hit area, not the visual.
 */
export function StageTabBar({
  stageTab,
  onSelect,
  chatTab,
  variant = 'stage',
  density = 'aaa',
  onNaturalWidth,
  toolbar,
  boardBadge,
  artifactsBadge,
}: StageTabBarProps): ReactElement {
  const surfaceOrder: readonly StageTab[] = ['board', 'jobs', 'browser', 'artifacts', ...(TEAMS_UI_RELEASED ? ['teams' as const] : []), 'admin'];
  const order: readonly SurfaceTab[] = [...(chatTab === undefined ? [] : ['chat' as const]), ...(variant === 'surface' ? surfaceOrder : TAB_ORDER).filter(tab => !isBrowserView() || tab !== 'browser')];
  // Help is opened from the top bar, F1 or the Help menu, and a document from a link to it, rather than from the strip, so while either shows no strip tab is selected.
  const activeTab: SurfaceTab = chatTab?.selected === true ? 'chat' : stageTab === 'help' || stageTab === 'document' || order.includes(stageTab) ? stageTab : 'board';
  const activeIndex = Math.max(0, order.indexOf(activeTab));
  const barRef = useRef<HTMLDivElement | null>(null);
  const tabsRef = useRef<HTMLDivElement | null>(null);

  const roving = useRovingTabIndex<HTMLElement>({
    itemCount: order.length,
    initialIndex: activeIndex,
    orientation: 'horizontal',
    wrap: true,
  });

  useEffect(() => {
    roving.setActiveIndex(activeIndex);
    // Only the controlled selection should reset the roving stop.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeIndex]);

  // Natural-width report: the inner wrapper is max-content, so its box IS
  // the bar's content requirement regardless of how wide the bar stretches;
  // bar padding is read from the computed style so rem scaling is included.
  useEffect(() => {
    const tabs = tabsRef.current;
    const bar = barRef.current;
    if (onNaturalWidth === undefined || tabs === null || bar === null) return undefined;
    const report = (): void => {
      const style = getComputedStyle(bar);
      const padding =
        (Number.parseFloat(style.paddingLeft) || 0) +
        (Number.parseFloat(style.paddingRight) || 0);
      onNaturalWidth(tabs.getBoundingClientRect().width + padding);
    };
    report();
    if (typeof ResizeObserver === 'undefined') return undefined;
    const observer = new ResizeObserver(report);
    observer.observe(tabs);
    return () => observer.disconnect();
  }, [onNaturalWidth]);

  const groupProps = roving.getGroupProps();

  const activate = (tab: SurfaceTab): void => {
    if (tab === 'chat') chatTab?.onSelect();
    else onSelect(tab);
  };

  return (
    <div
      ref={barRef}
      className="stage-tab-bar"
      data-stage-tabs
      data-variant={variant}
      role="tablist"
      aria-label="Stage"
      aria-orientation="horizontal"
      onFocus={groupProps.onFocus}
    >
      <div ref={tabsRef} className="stage-tab-bar__tabs">
        {order.map((tab, index) => {
          const itemProps = roving.getItemProps(index);
          const selected = tab === activeTab;
          return (
            <div key={tab} className="stage-tab-slot">
              <button
                type="button"
                ref={itemProps.ref}
                id={stageTabDomId(tab)}
                title={TAB_LABEL[tab]}
                role="tab"
                className="stage-tab target-size"
                aria-selected={selected}
                aria-controls={stagePanelDomId(tab)}
                tabIndex={itemProps.tabIndex}
                onClick={() => activate(tab)}
                onFocus={itemProps.onFocus}
                onKeyDown={itemProps.onKeyDown}
              >
                <span className="stage-tab__icon">{ICONS[tab]}</span>
                <span className="stage-tab__label">{TAB_LABEL[tab]}</span>
                {tab === 'board' ? <StageTabBadge badge={boardBadgeText(boardBadge)} /> : null}
                {tab === 'artifacts' ? <StageTabBadge badge={artifactsBadgeText(artifactsBadge)} /> : null}
              </button>
            </div>
          );
        })}
      </div>
      {variant === 'surface' && <span className="stage-tab-bar__density">{density === 'compact' ? 'Compact' : 'AAA'}</span>}
      {toolbar === undefined ? null : <div className="stage-tab-bar__toolbar">{toolbar}</div>}
    </div>
  );
}

export default StageTabBar;
