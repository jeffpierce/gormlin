import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';

type Act = (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;

export function isStopLoadingCommand(value?: string): boolean {
  const command = value?.trim().toLowerCase();
  return command === 'stop' || command === 'stop loading';
}

/**
 * Runs one typed browser command (the '>' verdict). Navigation goes through
 * navigate, which leaves an open answer first; stop and pinning act on the page
 * directly. False when the text names no command this browser has.
 */
export function runBrowserCommand(value: string, state: BrowserViewState, navigate: Act, act: Act): boolean {
  const command = value.trim().toLowerCase();
  if (command === 'reload' || command === 'reload page') { navigate('reload'); return true; }
  if (command === 'home' || command === 'go home') { navigate('home'); return true; }
  if (isStopLoadingCommand(command)) { act('stop'); return true; }
  if (command === 'open new tab' || command === 'new tab') { navigate('new_tab', 'about:blank'); return true; }
  if (command === 'new secure tab' || command === 'open new secure tab') { navigate('new_secure_tab', 'about:blank'); return true; }
  if (command === 'reopen closed tab') { navigate('reopen_closed_tab'); return true; }
  if (command === 'pin current tab' || command === 'unpin current tab') {
    const tab = state.tabs.find((candidate) => candidate.id === state.active_tab_id);
    if (tab) { act('set_tab_pinned', undefined, { tab_id: tab.id, pinned: command === 'pin current tab' }); return true; }
  }
  return false;
}
