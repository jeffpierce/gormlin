import { ArtifactLibrary } from './ArtifactLibrary';
import { useArtifactSurface } from './artifactSurface';

/** The Artifacts stage tab: the library over the shell's shared client and selection. */
export function ArtifactsStage() {
  const surface = useArtifactSurface();
  if (!surface) return <p className="stage__empty-copy">Artifacts unavailable.</p>;
  return <ArtifactLibrary client={surface.client} conversation={surface.conversationId}
    selected={surface.selection?.receipt ?? null}
    onSelect={(receipt) => surface.select(receipt, 'artifacts_tab', 'library_select')} refreshKey={surface.revision} />;
}
