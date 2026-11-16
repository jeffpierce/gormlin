import { useCallback } from 'react';
import type { BrowserOwnership } from '../browser/browserClient';
import type { BrowserControlApi } from '../browser/browserControl';
import { useAgentNavigationAnnouncement } from './useAgentNavigationAnnouncement';

export interface UseBrowserDrivingResult {
  readonly browserDriving: boolean;
  readonly stopAgent: () => void;
}

/** Browser ownership is host state. Tool stream activity is not an ownership signal. */
export function useBrowserDriving(
  inputOwner: BrowserOwnership,
  browser: Pick<BrowserControlApi, 'control' | 'state'>,
  onStopped?: () => void,
): UseBrowserDrivingResult {
  // Where an agent takes the browser is spoken while it drives.
  useAgentNavigationAnnouncement(browser.state);
  const stopAgent = useCallback((): void => {
    if (inputOwner.owner === null || (inputOwner.state !== 'agent' && inputOwner.state !== 'transition')) return;
    void browser.control('stop_agent').then((reply) => {
      // The event may precede the reply. Use the confirmed reply snapshot so
      // either delivery order announces only after cancellation and handoff.
      if (reply.outcome === 'accepted' && reply.input_owner?.state === 'human') onStopped?.();
    }).catch(() => undefined);
  }, [browser, inputOwner.owner, inputOwner.state, onStopped]);

  return { browserDriving: inputOwner.owner !== null && (inputOwner.state === 'agent' || inputOwner.state === 'transition'), stopAgent };
}

export default useBrowserDriving;
