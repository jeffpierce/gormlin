import { useState, type ReactElement } from 'react';
import type { BrowserControlAction } from './browserSchemas';

/**
 * Clears all history. Removing every visit has no undo, so the first press
 * only asks; leaving the button or pressing again within the same focus run
 * decides it.
 */
export function BrowserTrailClear({ disabled, empty, onAction }: {
  readonly disabled: boolean; readonly empty: boolean; readonly onAction: (action: BrowserControlAction) => void;
}): ReactElement {
  const [confirming, setConfirming] = useState(false);
  return <button type="button" className="browser-trail__toggle browser-trail__clear target-size" disabled={disabled || empty}
    onBlur={() => setConfirming(false)}
    onClick={() => { if (!confirming) { setConfirming(true); return; } setConfirming(false); onAction('history_clear'); }}>
    {confirming ? 'Confirm: clear all history' : 'Clear history'}
  </button>;
}

export default BrowserTrailClear;
