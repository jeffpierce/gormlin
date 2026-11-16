import { useCallback, useEffect, useRef, useState } from 'react';
import { BOARD_PANES, dropClosedConversations, giveBackPane, placeOnPane, type BoardPaneId, type BoardPanePlacements } from './boardPanePlacement';
import { readShellLayout, saveShellLayout } from './shellLayoutPreferences';
import { onBoardPaneOwnContentWanted, type BoardGiveBackSource, type BoardPlaceSource } from './boardPaneContext';

/** One decision about a Board pane, for the host's UI event log (module ui.events, surface board). */
export interface BoardPaneReport {
  readonly level: 'debug' | 'info';
  readonly event: 'board.pane.shown' | 'board.pane.returned' | 'board.pane.restored' | 'board.pane.narrow' | 'board.pane.drag';
  readonly conversationId?: string;
  readonly cause?: string;
  readonly fields: Readonly<Record<string, string | number | boolean>>;
}

export interface BoardPaneStore {
  readonly read: () => BoardPanePlacements;
  readonly write: (placements: BoardPanePlacements) => void;
}

export interface BoardPaneStateOptions {
  /** False in the narrow shell: placements are kept but panes show their own content. */
  readonly enabled: boolean;
  /** The conversations open in the window's tabs; null until the saved tabs have been restored. */
  readonly openIds: readonly string[] | null;
  readonly titleOf: (conversationId: string) => string;
  readonly report: (report: BoardPaneReport) => void;
  readonly announce: (text: string) => void;
  /** Brings the Board into view, so a choice made from the tab menu away from the Board shows its result. */
  readonly reveal: () => void;
  /** Where placements are kept: the shell's saved layout unless a fixture supplies its own. */
  readonly store?: BoardPaneStore;
}

const savedLayout: BoardPaneStore = {
  read: () => readShellLayout().boardPanes,
  write: (boardPanes) => saveShellLayout({ ...readShellLayout(), boardPanes }),
};

const shownPanes = (placements: BoardPanePlacements): string => BOARD_PANES.filter((pane) => placements[pane] !== undefined).join(',');

/** Owns which conversation each Board pane shows, which panes the Board has, and the receipts for both. */
export function useBoardPaneState(options: BoardPaneStateOptions) {
  const optionsRef = useRef(options); optionsRef.current = options;
  const [placements, setPlacements] = useState<BoardPanePlacements>(() => (options.store ?? savedLayout).read());
  const placementsRef = useRef(placements);
  const elements = useRef(new Map<BoardPaneId, HTMLElement>());
  const [panes, setPanes] = useState<readonly BoardPaneId[]>([]);

  const commit = useCallback((next: BoardPanePlacements) => {
    placementsRef.current = next; setPlacements(next);
    (optionsRef.current.store ?? savedLayout).write(next);
  }, []);

  const register = useCallback((pane: BoardPaneId, element: HTMLElement) => {
    elements.current.set(pane, element);
    setPanes(BOARD_PANES.filter((id) => elements.current.has(id)));
    return () => {
      if (elements.current.get(pane) === element) elements.current.delete(pane);
      setPanes(BOARD_PANES.filter((id) => elements.current.has(id)));
    };
  }, []);

  const place = useCallback((pane: BoardPaneId, conversationId: string, source: BoardPlaceSource) => {
    const { enabled, titleOf, report, announce, reveal } = optionsRef.current;
    if (!enabled) {
      report({ level: 'debug', event: 'board.pane.shown', conversationId, cause: 'narrow_shell', fields: { pane, source, decision: 'refused' } });
      return;
    }
    const result = placeOnPane(placementsRef.current, pane, conversationId);
    report({ level: result.decision === 'unchanged' ? 'debug' : 'info', event: 'board.pane.shown', conversationId,
      fields: { pane, source, decision: result.decision, ...(result.replaced === undefined ? {} : { replaced_conversation_id: result.replaced }),
        ...(result.movedFrom === undefined ? {} : { from_pane: result.movedFrom }) } });
    if (result.decision !== 'unchanged') commit(result.placements);
    // Revealing announces the stage change; the result is announced after it so it is the line that is read.
    if (source === 'menu') reveal();
    announce(`${titleOf(conversationId)} is on the Board.`);
  }, [commit]);

  const giveBack = useCallback((pane: BoardPaneId, source: BoardGiveBackSource) => {
    const { titleOf, report, announce } = optionsRef.current;
    const result = giveBackPane(placementsRef.current, pane);
    if (result.conversationId === undefined) {
      report({ level: 'debug', event: 'board.pane.returned', cause: 'pane_shows_own_content', fields: { pane, source, decision: 'unchanged' } });
      return;
    }
    commit(result.placements);
    report({ level: 'info', event: 'board.pane.returned', conversationId: result.conversationId, cause: source === 'navigation' ? 'operator_sent_to_pane_content' : 'operator',
      fields: { pane, source, decision: 'own_content' } });
    announce(`${titleOf(result.conversationId)} is off the Board.`);
  }, [commit]);

  // Being sent to a hold or a review shows that pane's own content, so a placed conversation never covers it.
  useEffect(() => onBoardPaneOwnContentWanted((pane) => giveBack(pane, 'navigation')), [giveBack]);

  // A conversation that left the window's tabs gives its pane back. Close tab, archive and delete all take
  // the tab away before the conversation list is read again, so the receipt names the one thing observed.
  // The first time the saved tabs are known, the placements saved with the layout are kept or given back.
  const restoreChecked = useRef(false);
  const openKey = options.openIds === null ? null : options.openIds.join('\n');
  useEffect(() => {
    const open = optionsRef.current.openIds;
    if (open === null) return;
    const saved = restoreChecked.current ? '' : shownPanes(placementsRef.current);
    restoreChecked.current = true;
    const result = dropClosedConversations(placementsRef.current, new Set(open));
    const kept = shownPanes(result.placements);
    if (saved !== '') optionsRef.current.report({ level: 'info', event: 'board.pane.restored', cause: 'saved_layout',
      fields: { panes: saved, kept: kept || 'none', decision: result.removed.length === 0 ? 'kept' : kept === '' ? 'all_given_back' : 'some_given_back' } });
    if (result.removed.length === 0) return;
    commit(result.placements);
    for (const item of result.removed) optionsRef.current.report({ level: 'info', event: 'board.pane.returned', conversationId: item.conversationId,
      cause: 'conversation_left_window_tabs', fields: { pane: item.pane, source: 'window_tabs', decision: 'own_content' } });
  }, [openKey, commit]);

  useEffect(() => {
    const shown = shownPanes(placementsRef.current);
    if (!options.enabled && shown !== '') optionsRef.current.report({ level: 'debug', event: 'board.pane.narrow', cause: 'narrow_shell',
      fields: { panes: shown, decision: 'own_content_until_wide' } });
  }, [options.enabled]);

  return { placements, panes, elements, register, place, giveBack };
}
