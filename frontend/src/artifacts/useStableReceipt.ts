import { useRef } from 'react';
import type { ArtifactReceipt } from './artifactTypes';

/** The same receipt object while its identity (id, version, digest) is unchanged, so a redraw never restarts a preview or viewer. */
export function useStableReceipt(receipt: ArtifactReceipt | null): ArtifactReceipt | null {
  const held = useRef<ArtifactReceipt | null>(null);
  if (receipt === null) held.current = null;
  else if (held.current === null || held.current.id !== receipt.id || held.current.version !== receipt.version || held.current.digest !== receipt.digest) held.current = receipt;
  return held.current;
}
