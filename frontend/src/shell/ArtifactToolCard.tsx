import { useEffect, useMemo, useState } from 'react';
import { useStableReceipt } from '../artifacts/useStableReceipt';
import { ArtifactInline } from '../artifacts/ArtifactInline';
import { useArtifactSurface } from '../artifacts/artifactSurface';
import { withLegacyContent } from '../artifacts/legacyArtifactClient';
import type { ArtifactReceipt } from '../artifacts/artifactTypes';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { ArtifactToolResult } from './artifactDocument';

/**
 * The artifact tool's result as a card in the chat row, collapsed or open. Outside the shell (no surface) it draws nothing.
 * A result that history shortened names only the artifact, so its receipt is read back from the host.
 */
export function ArtifactToolCard({ result }: { result: ArtifactToolResult }) {
  const surface = useArtifactSurface();
  const client = surface?.client;
  const [read, setRead] = useState<ArtifactReceipt | null>(null);
  const [unreadable, setUnreadable] = useState(false);
  const refId = result.kind === 'ref' ? result.id : '';
  const refVersion = result.kind === 'ref' ? result.version : 0;
  useEffect(() => {
    if (!client || refId === '') return undefined;
    let active = true; setRead(null); setUnreadable(false);
    void client.read(refId, refVersion).then((value) => { if (active) setRead(value); }).catch((cause: unknown) => {
      if (!active) return;
      setUnreadable(true);
      reportActiveUIEvent({ level: 'warn', event: 'artifact.render_failed', surface: 'chat', cause: cause instanceof Error ? cause.message || cause.name : 'receipt_read_failed',
        fields: { id: refId, version: refVersion, family: 'unknown', size: 0, digest: 'unavailable', surface: 'chat' } });
    });
    return () => { active = false; };
  }, [client, refId, refVersion]);
  const receipt = useStableReceipt(result.kind === 'ref' ? read : result.receipt);
  const content = result.kind === 'legacy' ? result.content : undefined;
  const effective = useMemo(() => client && receipt && content !== undefined ? withLegacyContent(client, receipt, content) : client, [client, receipt, content]);
  if (!surface || !effective) return null;
  if (unreadable) return <section className="gormlinArtifact gormlinArtifact--inline" aria-label="Artifact"><p className="gormlinArtifact__error" role="alert">This artifact could not be read back from the host. It may have been removed.</p></section>;
  if (!receipt) return <section className="gormlinArtifact gormlinArtifact--inline" aria-label="Artifact"><p role="status">Loading artifact…</p></section>;
  return <ArtifactInline receipt={receipt} client={effective} onOpen={() => surface.openInTab(receipt)} />;
}
