import { useEffect } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import { startupShellLayout } from './shellLayoutPreferences';
import { startupPanelFields } from './startupPanel';

let reported = false;

/**
 * Tells the host which panel this page load opened on and why (shell.panel.startup), once per page, as soon
 * as the host connection is ready; the line sits next to chat.first_paint in the log.
 */
export function useStartupPanelEvent(client: Pick<HostClient, 'uiEvent'>, ready: HostReady | null): void {
  useEffect(() => {
    if (reported || ready === null) return;
    reported = true;
    const { saved, chosen } = startupShellLayout();
    const dropped = (error: unknown) => console.warn('shell.panel.startup.emit_failed', error instanceof Error ? error.message : 'unknown',
      'effect: host not told which panel opened');
    try {
      void client.uiEvent({ level: 'info', event: 'shell.panel.startup', surface: 'shell', cause: chosen.cause,
        fields: startupPanelFields(saved, chosen) }).catch(dropped);
    } catch (error) { dropped(error); }
  }, [client, ready]);
}
