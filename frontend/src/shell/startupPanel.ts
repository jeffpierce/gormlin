import type { StageTab } from './useShellState';

// Which panel the app opens on. Ruling gormlin:153: the chat paints first, whatever was open when the app
// last quit. The saved layout still remembers the person's other choices (split sizes, density, review
// layout), but not which panel was in front: a saved Browser stage would mount the native browser view
// before the chat has painted, and a saved "chat hidden" would open on a different panel.

export interface SavedPanel {
  readonly stageTab: StageTab;
  readonly compactChat: boolean;
  readonly chatCollapsed: boolean;
}

export interface StartupPanel {
  readonly panel: 'chat';
  readonly cause: 'startup_always_chat';
  readonly stageTab: StageTab;
  readonly compactChat: true;
  readonly chatCollapsed: false;
  /** True when the saved layout would have opened somewhere else. */
  readonly overrode: boolean;
}

/** The stage the wide layout shows beside the chat when the saved one was Browser. */
const STAGE_WHEN_BROWSER_SAVED: StageTab = 'board';

export function startupPanel(saved: SavedPanel): StartupPanel {
  const stageTab = saved.stageTab === 'browser' ? STAGE_WHEN_BROWSER_SAVED : saved.stageTab;
  const overrode = stageTab !== saved.stageTab || !saved.compactChat || saved.chatCollapsed;
  return { panel: 'chat', cause: 'startup_always_chat', stageTab, compactChat: true, chatCollapsed: false, overrode };
}

/** The log fields of the startup choice: what was saved, what was opened. */
export function startupPanelFields(saved: SavedPanel, chosen: StartupPanel): Record<string, string | boolean> {
  return {
    panel: chosen.panel, overrode_saved: chosen.overrode,
    saved_stage_tab: saved.stageTab, saved_compact_chat: saved.compactChat, saved_chat_collapsed: saved.chatCollapsed,
    stage_tab: chosen.stageTab,
  };
}

// A host quit reports its progress through browser.state.close. Only a blocked close, which waits for the
// person to press "Retry closing", or a page dialog held open by the quit, is something to show; "closing" and "saving" are the host working and
// must never move the person's selection (or the layout saved with it).
export interface CloseStatusLike {
  readonly attempt: string;
  readonly phase: string;
  readonly retryable: boolean;
}

export function closeNeedsBrowserSurface(close: CloseStatusLike | null | undefined, pageDialogs = 0): boolean {
  // A page dialog (such as a leave-page prompt) held open by the quit is also waiting for the person.
  return close !== null && close !== undefined && (close.retryable === true || pageDialogs > 0);
}
