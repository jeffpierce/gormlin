import { useEffect } from 'react';
import type { HostClient, HostReady } from '../bridge/client';

/** The host's name for the report (internal/bridge/ui_event_pointer.go). */
const SHELL_POINTER_DOWN = 'shell.pointer.down';

function linuxHost(): boolean {
  return typeof navigator !== 'undefined' && navigator.platform.startsWith('Linux');
}

/**
 * On Linux each web page is its own X window, and it keeps the keyboard after
 * the operator clicks the chat box, the address bar or a panel, so typed keys
 * would go on into the page. Every trusted pointer press in this document is
 * reported, and the host takes the keyboard from the page for the application.
 * A press on the page itself lands in the page's window and never reaches this
 * document. Windows and macOS hand the keyboard over natively; nothing is sent.
 */
export function useShellPointerClaim(client: Pick<HostClient, 'uiEvent'>, ready: HostReady | null): void {
  useEffect(() => {
    if (ready === null || typeof document === 'undefined' || !linuxHost()) return undefined;
    const claim = (event: PointerEvent): void => {
      if (!event.isTrusted) return;
      void client.uiEvent({ level: 'debug', event: SHELL_POINTER_DOWN, surface: 'shell' }).catch(() => undefined);
    };
    document.addEventListener('pointerdown', claim, { capture: true, passive: true });
    return () => document.removeEventListener('pointerdown', claim, { capture: true });
  }, [client, ready]);
}
