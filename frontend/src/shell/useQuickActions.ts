import { useMemo } from 'react';
import type { useBrowserDriving } from './useBrowserDriving';
import type { ConversationWorkflowControlsHandle } from './ConversationWorkflowControls';
import type { QuickAction } from './QuickActions';
import type { StageTab } from './StageTabBar';
import { TEAMS_UI_RELEASED } from './releaseFeatures';
import type { useUsageDialog } from './useUsageDialog';

interface QuickActionSources {
  readonly openStage: (tab: StageTab) => void;
  readonly usage: ReturnType<typeof useUsageDialog>;
  readonly conversationPickerRef: { current: ConversationWorkflowControlsHandle | null };
  readonly newConversation: () => void;
  readonly driving: ReturnType<typeof useBrowserDriving>;
}

/** The palette's action list. Stop agent is listed only while an agent drives the browser, so every listed action works. */
export function useQuickActions({ openStage, usage, conversationPickerRef, newConversation, driving }: QuickActionSources): readonly QuickAction[] {
  return useMemo(() => {
    const list: QuickAction[] = [
      { id: 'board', label: 'Open Board', run: () => openStage('board') },
      { id: 'jobs', label: 'Open Jobs', hint: 'Ctrl+7', run: () => openStage('jobs') },
      { id: 'browser', label: 'Open Browser', hint: 'Ctrl+6', run: () => openStage('browser') },
      ...(TEAMS_UI_RELEASED ? [{ id: 'teams', label: 'Open Teams', hint: 'Ctrl+5', run: () => openStage('teams') }] : []),
      { id: 'admin', label: 'Open Admin', run: () => openStage('admin') },
      { id: 'help', label: 'Open Help', hint: 'F1', run: () => openStage('help') },
      { id: 'new', label: 'New conversation', run: newConversation },
      { id: 'search', label: 'Search conversations', hint: 'Ctrl+K', run: () => conversationPickerRef.current?.openSearch() },
      { id: 'usage', label: 'Open usage detail', hint: 'Ctrl+8', run: usage.open },
    ];
    if (driving.browserDriving) list.push({ id: 'stop-agent', label: 'Stop the agent driving the browser', hint: 'Esc', run: driving.stopAgent });
    return list;
  }, [openStage, usage.open, conversationPickerRef, newConversation, driving.browserDriving, driving.stopAgent]);
}
