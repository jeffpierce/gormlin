import { useEffect, useRef } from 'react';
import type { FocusZone } from './useFocusZones';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';

export interface KeyboardMapCallbacks {
  enabled?: boolean;
  announce?: (message: string) => void;
  agentDriving?: boolean;
  onStopAgent?: () => void;
  closeModal?: () => void;
  closeMenu?: () => void;
  closeSuggestions?: () => void;
  collapseChat?: () => void;
  focusChat?: () => void;
  focusStage?: () => void;
  openBrowser?: () => void;
  openJobs?: () => void;
  openTeams?: () => void;
  openUsage?: () => void;
  openPicker?: () => void;
  openSearch?: () => void;
  /** F1: open the in-app manual. */
  openHelp?: () => void;
  /** Ctrl/Cmd+Shift+P. Ctrl+K stays on conversation search. */
  openQuickActions?: () => void;
  /** Ctrl/Cmd+B with focus in a conversation: run its waiting commands in the background; false leaves the key alone. */
  runInBackground?: (origin: EventTarget | null) => boolean;
}

function call(callback: (() => void) | undefined): boolean {
  if (callback === undefined) return false;
  callback();
  return true;
}

/** Install the shell's injected, non-DOM keyboard command map. */
export function useKeyboardMap(callbacks: KeyboardMapCallbacks = {}): void {
  const callbacksRef = useRef(callbacks);
  callbacksRef.current = callbacks;
  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent): void => {
      if (event.defaultPrevented) return;
      if (event.target instanceof Element && event.target.closest('[aria-modal="true"]')) return;
      const current = callbacksRef.current;
      if (current.enabled === false) return;
      const ctrl = event.ctrlKey || event.metaKey;
      if (event.key === 'F1' && !ctrl && !event.altKey && !event.shiftKey && current.openHelp !== undefined) {
        event.preventDefault();
        current.openHelp();
        return;
      }
      if (ctrl && event.shiftKey && !event.altKey && event.key.toLowerCase() === 'p' && current.openQuickActions !== undefined) {
        event.preventDefault();
        current.openQuickActions();
        return;
      }
      if (ctrl && !event.altKey && !event.shiftKey) {
        const actions: Record<string, (() => void) | undefined> = {
          '1': current.focusChat,
          '2': current.focusStage,
          '5': current.openTeams,
          '6': current.openBrowser,
          '7': current.openJobs,
          '8': current.openUsage,
          '\\': current.collapseChat,
        };
        const action = actions[event.key];
        if (call(action)) {
          event.preventDefault();
          return;
        }
        if (event.key.toLowerCase() === 'k') {
          event.preventDefault();
          current.openSearch?.();
          return;
        }
        if (event.key.toLowerCase() === 'b' && current.runInBackground?.(event.target)) {
          event.preventDefault();
          return;
        }
      }

      if (event.key !== 'Escape') return;
      // Esc that cancels an input method's composition in any field closes nothing and stops no agent.
      if (inputMethodOwnsKey(event, 'app_escape', 'shell')) return;

      /*
       * Escape precedence is intentional:
       * 1. An open modal, menu, or suggestions panel consumes Escape first;
       *    this is the existing close-callback chain below, matching the
       *    accessibility design.
       * 2. Otherwise, an actively driving agent wins and is stopped.
       * 3. Otherwise, preserve the existing no-op/default Escape behaviour.
       *
       * The early return after `closed` prevents one keypress from both
       * closing an overlay and stopping the agent.
       * Existing bindings remain: Ctrl/Cmd+1 chat, +2 stage, +5 Teams,
       * +6 Browser, +7 Jobs, +8 Usage, +\\ collapse chat, +K the header's
       * search field, and +B (focus in a conversation) Run in background;
       * Escape still closes the three surfaces.
       */
      const closed = [
        current.closeModal,
        current.closeMenu,
        current.closeSuggestions,
      ].some(call);
      if (closed) {
        event.preventDefault();
        return;
      }
      if (current.agentDriving) {
        call(current.onStopAgent);
        event.preventDefault();
      }
    };

    // Run after component/document handlers so closing a menu with Escape
    // cannot also stop a browser agent or trigger a background shortcut.
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, []);
}

export type KeyboardZone = FocusZone;
