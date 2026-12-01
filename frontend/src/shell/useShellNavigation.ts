import { useCallback, useEffect, useState } from 'react';
import type { StageTab } from './Stage';
import type { FocusZone, useFocusZones } from './useFocusZones';
import { readShellLayout, saveShellLayout, startupShellLayout } from './shellLayoutPreferences';
import { TEAMS_UI_RELEASED } from './releaseFeatures';

type Focus = Pick<ReturnType<typeof useFocusZones>, 'activeZone' | 'focusZone'>;

interface ShellNavigationOptions {
  setStageTab: (tab: StageTab) => void;
  announce: (priority: 'assertive' | 'polite', message: string) => void;
  compact: boolean;
  focus: Focus;
  resume: (id: string) => Promise<unknown>;
}

const STAGE_LABEL: Record<StageTab, string> = {
  board: 'Board', jobs: 'Jobs', browser: 'Browser', artifacts: 'Artifacts', teams: 'Teams', admin: 'Admin', help: 'Help', document: 'Document',
};

export function useShellNavigation({ setStageTab, announce, compact, focus, resume }: ShellNavigationOptions) {
  const [initialLayout] = useState(() => startupShellLayout().layout);
  const [compactChat, setCompactChat] = useState(initialLayout.compactChat);
  const [chatCollapsed, setChatCollapsed] = useState(initialLayout.chatCollapsed);
  useEffect(() => {
    saveShellLayout({ ...readShellLayout(), compactChat, chatCollapsed });
  }, [compactChat, chatCollapsed]);
  const openChat = useCallback(() => {
    setCompactChat(true);
    setChatCollapsed(false);
  }, []);
  const openStage = useCallback((tab: StageTab) => {
    if (tab === 'teams' && !TEAMS_UI_RELEASED) {
      console.info('shell.stage.unreleased', { tab, source: 'navigation', landed: 'chat' });
      openChat();
      return;
    }
    setCompactChat(false);
    setStageTab(tab);
    announce('polite', `Stage. ${STAGE_LABEL[tab]}.`);
  }, [announce, openChat, setStageTab]);
  const openConversation = async (id: string) => {
    await resume(id);
    openChat();
    requestAnimationFrame(() => focus.focusZone('chat'));
  };
  const collapseChat = useCallback(() => {
    if (compact) return;
    const next = !chatCollapsed;
    setChatCollapsed(next);
    announce('polite', next ? 'Chat pane collapsed.' : 'Chat pane restored.');
    if (next && focus.activeZone === 'chat') {
      requestAnimationFrame(() => focus.focusZone('stage'));
    }
  }, [announce, chatCollapsed, compact, focus]);
  const revealZone = (zone: FocusZone) => {
    if (zone === 'chat') openChat();
    if (zone === 'stage') {
      setCompactChat(false);
      setChatCollapsed(false);
    }
  };
  return { compactChat, setCompactChat, chatCollapsed, openStage, openChat, openConversation, collapseChat, revealZone };
}
