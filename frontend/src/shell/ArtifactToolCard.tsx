import { useMemo } from 'react';
import { useStableReceipt } from '../artifacts/useStableReceipt';
import { ArtifactInline } from '../artifacts/ArtifactInline';
import { useArtifactSurface } from '../artifacts/artifactSurface';
import { withLegacyContent } from '../artifacts/legacyArtifactClient';
import type { ArtifactToolResult } from './artifactDocument';
import { useArtifactToolReceipt } from './useArtifactToolReceipt';

/**
 * The artifact tool's result as a card in the chat row, collapsed or open. Outside the shell (no surface) it draws nothing.
 * A result that history shortened names only the artifact (or, for an older one, its digest), so its receipt is read back
 * from the host; an older result that carried its content keeps drawing from it when the host has no record.
 */
export function ArtifactToolCard({ result }: { result: ArtifactToolResult }) {
  const surface = useArtifactSurface();
  const client = surface?.client;
  const { receipt: resolved, unreadable } = useArtifactToolReceipt(result, client);
  const receipt = useStableReceipt(resolved);
  const content = result.kind === 'legacy' ? result.content : undefined;
  const standIn = result.kind === 'legacy' || result.kind === 'ref';
  const effective = useMemo(() => client && receipt && standIn ? withLegacyContent(client, receipt, content) : client, [client, receipt, content, standIn]);
  if (!surface || !effective) return null;
  if (unreadable) return <section className="gormlinArtifact gormlinArtifact--inline" aria-label="Artifact"><p className="gormlinArtifact__error" role="alert">This artifact could not be read back from the host. It may have been removed.</p></section>;
  if (!receipt) return <section className="gormlinArtifact gormlinArtifact--inline" aria-label="Artifact"><p role="status">Loading artifact…</p></section>;
  return <ArtifactInline receipt={receipt} client={effective} onOpen={() => surface.openInTab(receipt)} />;
}
