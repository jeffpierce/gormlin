import { useKeyboardMap } from './useKeyboardMap';
import { useBrowserChatbarFocus } from './useBrowserChatbarFocus';
import type { useAnnouncer } from './useAnnouncer';
import type { useBrowserDriving } from './useBrowserDriving';
import type { useBrowserControl } from '../browser/browserControl';
import type { useFocusZones } from './useFocusZones';
import type { useShellNavigation } from './useShellNavigation';
import type { useUsageDialog } from './useUsageDialog';
import type { useShellState } from './useShellState';
import type { ConversationWorkflowControlsHandle } from './ConversationWorkflowControls';

interface ShellKeyboardOptions {
  enabled: boolean;
  announce: ReturnType<typeof useAnnouncer>['announce'];
  driving: ReturnType<typeof useBrowserDriving>;
  browser: ReturnType<typeof useBrowserControl>;
  focus: ReturnType<typeof useFocusZones>;
  navigation: ReturnType<typeof useShellNavigation>;
  usage: ReturnType<typeof useUsageDialog>;
  conversationPickerRef: { current: ConversationWorkflowControlsHandle | null };
  usageModalOpen: ReturnType<typeof useShellState>['usageModalOpen'];
  openQuickActions: () => void;
}

export function useShellKeyboard({ enabled, announce, driving, browser, focus, navigation, usage,
  conversationPickerRef, usageModalOpen, openQuickActions }: ShellKeyboardOptions) {
  const focusBrowserChatbar = useBrowserChatbarFocus(() => navigation.openStage('browser'));
  useKeyboardMap({
    enabled,
    announce: (message) => announce('polite', message),
    agentDriving: driving.browserDriving,
    onStopAgent: driving.stopAgent,
    focusChat: () => {
      // Focus after compact mode mounts the chat tab.
      navigation.openChat();
      requestAnimationFrame(() => focus.focusZone('chat'));
    },
    focusStage: () => focus.focusZone('stage'),
    collapseChat: navigation.collapseChat,
    openTeams: () => navigation.openStage('teams'),
    openBrowser: focusBrowserChatbar,
    openJobs: () => navigation.openStage('jobs'),
    openUsage: usage.open,
    openQuickActions,
    openSearch: () => conversationPickerRef.current?.openSearch(),
    openPicker: () => conversationPickerRef.current?.openSearch(),
    closeModal: usageModalOpen ? usage.close : undefined,
  });
}
