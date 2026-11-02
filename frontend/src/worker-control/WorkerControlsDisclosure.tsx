import { useState } from 'react';
import type { LiveControlClient } from '../bridge/liveControlClient';
import LiveWorkerControls from './LiveWorkerControls';

// Read capabilities only after the operator opens the controls. Keep the
// component mounted afterwards so collapsing it cannot discard a pending click.
export default function WorkerControlsDisclosure({ client, operationId, terminal = false }: {
  readonly client: LiveControlClient;
  readonly operationId: string;
  readonly terminal?: boolean;
}) {
  const [activated, setActivated] = useState(false);
  return <details onToggle={(event) => { if (event.currentTarget.open) setActivated(true); }}>
    <summary>Worker controls and retained receipts</summary>
    {activated && <LiveWorkerControls client={client} operationId={operationId} terminal={terminal} />}
  </details>;
}
