import { useKeyboardMap } from './useKeyboardMap';
import { useBrowserChatbarFocus } from './useBrowserChatbarFocus';
import { usePageShellShortcuts } from './usePageShellShortcuts';
import { useBusyActivationGuard } from '../primitives/keyboard/busyActivation';
import { TEAMS_UI_RELEASED } from './releaseFeatures';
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
  openHelp: () => void;
  runInBackground?: (origin: EventTarget | null) => boolean;
}

export function useShellKeyboard({ enabled, announce, driving, browser, focus, navigation, usage,
  conversationPickerRef, usageModalOpen, openQuickActions, openHelp, runInBackground }: ShellKeyboardOptions) {
  const focusBrowserChatbar = useBrowserChatbarFocus(() => navigation.openStage('browser'));
  // Ctrl+K: the header's search field, which searches saved conversation titles.
  const openSearch = () => conversationPickerRef.current?.openSearch();
  useBusyActivationGuard();
  // The same chord from a web page that left it unhandled (shim_keyboard.c).
  usePageShellShortcuts(browser.state, enabled ? openSearch : undefined);
  useKeyboardMap({
    enabled,
    announce: (message) => announce('polite', message),
    agentDriving: driving.browserDriving,
    onStopAgent: driving.stopAgent,
    focusChat: () => {
      // Focus after compact mode mounts the chat tab.
      const intentRevision = focus.requestFocusZoneIntent('chat');
      navigation.openChat();
      requestAnimationFrame(() => focus.focusZone('chat', intentRevision));
    },
    focusStage: () => focus.focusZone('stage'),
    collapseChat: navigation.collapseChat,
    // Unbound while Teams is unreleased, so Ctrl+5 is left to the page.
    openTeams: TEAMS_UI_RELEASED ? () => navigation.openStage('teams') : undefined,
    openBrowser: focusBrowserChatbar,
    openJobs: () => navigation.openStage('jobs'),
    openUsage: usage.open,
    openQuickActions,
    openHelp,
    openSearch,
    openPicker: openSearch,
    closeModal: usageModalOpen ? usage.close : undefined,
    runInBackground,
  });
}
