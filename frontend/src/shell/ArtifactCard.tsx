import type { ArtifactDocument } from './artifactDocument';

export function ArtifactCard({ document }: { readonly document: ArtifactDocument }) {
  const open = (): void => { window.dispatchEvent(new CustomEvent('gormlin:artifact-open', { detail: document })); };
  return <section className="artifactCard" aria-label="Document artifact">
    <div><strong>{document.title}</strong><span>{document.kind.toUpperCase()} · v{document.version}</span></div>
    <button type="button" onClick={open}>Open</button>
  </section>;
}
