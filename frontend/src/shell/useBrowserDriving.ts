import { useCallback } from 'react';
import type { BrowserInputOwnerPayload } from '../bridge/schemas';
import type { BrowserControlApi } from '../browser/browserControl';

export interface UseBrowserDrivingResult {
  readonly browserDriving: boolean;
  readonly stopAgent: () => void;
}

/** Browser ownership is host state. Tool stream activity is not an ownership signal. */
export function useBrowserDriving(
  inputOwner: BrowserInputOwnerPayload,
  browser: Pick<BrowserControlApi, 'control'>,
  onStopped?: () => void,
): UseBrowserDrivingResult {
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
