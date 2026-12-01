import type { Density, PanePosition, StageLayout, StageTab } from './useShellState';
import { TEAMS_UI_RELEASED } from './releaseFeatures';
import { NO_PLACEMENTS, readBoardPanePlacements, type BoardPanePlacements } from './boardPanePlacement';
import { startupPanel, type SavedPanel, type StartupPanel } from './startupPanel';

const KEY = 'gormlin.shell.layout.v1';
export interface ShellLayoutPreferences {
  readonly stageTab: StageTab;
  readonly stageLayout: StageLayout;
  readonly panePosition: PanePosition;
  readonly chatSplit: number;
  readonly densityOverride: Density | null;
  readonly compactChat: boolean;
  readonly chatCollapsed: boolean;
  readonly reviewLayout: 'single' | 'stacked' | 'side';
  readonly reviewStack: number;
  readonly reviewSide: number;
  /** Conversations shown in Board panes in place of the pane's own content (boardPanePlacement.ts). */
  readonly boardPanes: BoardPanePlacements;
}
export const DEFAULT_SHELL_LAYOUT: ShellLayoutPreferences = {
  stageTab: 'board', stageLayout: 'single', panePosition: 'left', chatSplit: 40,
  densityOverride: null, compactChat: true, chatCollapsed: false,
  reviewLayout: 'stacked', reviewStack: 54, reviewSide: (1.1 / 2.1) * 100, boardPanes: NO_PLACEMENTS,
};
const tabs = ['board', 'browser', 'jobs', 'artifacts', 'admin', ...(TEAMS_UI_RELEASED ? ['teams'] : [])];
const layouts = ['single', 'stacked', 'side'];
const bounded = (value: unknown, min: number, max: number, fallback: number): number =>
  typeof value === 'number' && Number.isFinite(value) ? Math.min(max, Math.max(min, value)) : fallback;

export function readShellLayout(): ShellLayoutPreferences {
  try {
    const raw = window.localStorage.getItem(KEY);
    if (!raw) return DEFAULT_SHELL_LAYOUT;
    const value = JSON.parse(raw) as Record<string, unknown>;
    // A Teams stage saved while Teams was released lands on Chat, not a blank stage.
    const unreleasedTeams = !TEAMS_UI_RELEASED && value.stageTab === 'teams';
    if (unreleasedTeams) console.info('shell.stage.unreleased', { tab: 'teams', source: 'saved_layout', landed: 'chat' });
    return {
      stageTab: tabs.includes(String(value.stageTab)) ? value.stageTab as StageTab : DEFAULT_SHELL_LAYOUT.stageTab,
      stageLayout: layouts.includes(String(value.stageLayout)) ? value.stageLayout as StageLayout : DEFAULT_SHELL_LAYOUT.stageLayout,
      panePosition: value.panePosition === 'right' ? 'right' : 'left',
      chatSplit: bounded(value.chatSplit, 28, 60, DEFAULT_SHELL_LAYOUT.chatSplit),
      densityOverride: value.densityOverride === 'aaa' || value.densityOverride === 'compact' ? value.densityOverride : null,
      compactChat: unreleasedTeams ? true : typeof value.compactChat === 'boolean' ? value.compactChat : DEFAULT_SHELL_LAYOUT.compactChat,
      chatCollapsed: unreleasedTeams ? false : typeof value.chatCollapsed === 'boolean' ? value.chatCollapsed : DEFAULT_SHELL_LAYOUT.chatCollapsed,
      reviewLayout: layouts.includes(String(value.reviewLayout)) ? value.reviewLayout as ShellLayoutPreferences['reviewLayout'] : DEFAULT_SHELL_LAYOUT.reviewLayout,
      reviewStack: bounded(value.reviewStack, 20, 80, DEFAULT_SHELL_LAYOUT.reviewStack),
      reviewSide: bounded(value.reviewSide, 20, 80, DEFAULT_SHELL_LAYOUT.reviewSide),
      boardPanes: readBoardPanePlacements(value.boardPanes),
    };
  } catch (cause: unknown) {
    console.warn('shell.layout.restore_failed', { cause_kind: cause instanceof Error ? cause.name : typeof cause, effect: 'default layout used' });
    return DEFAULT_SHELL_LAYOUT;
  }
}

export interface StartupShellLayout {
  readonly layout: ShellLayoutPreferences;
  readonly saved: SavedPanel;
  readonly chosen: StartupPanel;
}
let startup: StartupShellLayout | undefined;
/**
 * The layout this page load opens with: the saved layout, but always on the chat panel (see startupPanel.ts).
 * Decided once per page load, so every hook that seeds its state from it agrees and the choice is logged once.
 */
export function startupShellLayout(): StartupShellLayout {
  if (startup === undefined) {
    const saved = readShellLayout();
    const chosen = startupPanel(saved);
    startup = { saved, chosen, layout: { ...saved, stageTab: chosen.stageTab, compactChat: chosen.compactChat, chatCollapsed: chosen.chatCollapsed } };
  }
  return startup;
}

export function saveShellLayout(value: ShellLayoutPreferences): void {
  try { window.localStorage.setItem(KEY, JSON.stringify(value)); }
  catch (cause: unknown) { console.warn('shell.layout.save_failed', { cause_kind: cause instanceof Error ? cause.name : typeof cause, effect: 'layout change not remembered' }); }
}
