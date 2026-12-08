import { useEffect, useState } from 'react';
import type { ArtifactClient, ArtifactPreview, ArtifactReceipt } from './artifactTypes';
import { artifactPresentation } from './artifactTypes';
import { artifactFailure, artifactOpened, artifactPreviewArrived, artifactProvenance, artifactShown, formatArtifactSize } from './artifactHelpers';
import type { ArtifactSurfaceKind } from './artifactHelpers';
import { ArtifactContent } from './ArtifactContent';

/**
 * An artifact in a chat card. Image, SVG, HTML, diagram, PDF, spreadsheet, slide, audio, video and archive (its first entries) families draw in place;
 * markdown, code and text show the head of their text; a document or other file is a title card. Whatever the family, the
 * actions stay: Open (the Artifacts tab), Download, and Open in app. A preview that cannot be drawn says so, keeps them, and offers Try again.
 */
export function ArtifactInline({ receipt, client, onOpen, surface = 'chat' }: {
  receipt: ArtifactReceipt; client: ArtifactClient; onOpen: () => void; surface?: ArtifactSurfaceKind;
}) {
  const form = artifactPresentation(receipt.family);
  const [preview, setPreview] = useState<ArtifactPreview | null>(null);
  const [error, setError] = useState('');
  const [actionError, setActionError] = useState('');
  // A failed preview request can be asked again, as in the preview pane: retry bumps this, and the request runs once more.
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    let active = true;
    setPreview(null); setError('');
    if (form === 'card') { artifactShown(receipt, surface, form); return undefined; }
    void client.preview(receipt, { mode: 'inline' }).then((value) => {
      if (!active) return;
      setPreview(value); artifactShown(receipt, surface, form); artifactPreviewArrived();
    }).catch((cause: unknown) => { if (active) setError(artifactFailure(receipt, cause, surface, 'preview')); });
    return () => { active = false; };
  }, [client, receipt, form, surface, retry]);
  const download = client.downloadHref(receipt);
  return <article className="gormlinArtifact gormlinArtifact--inline" data-artifact-family={receipt.family} aria-label={`${receipt.title}, ${receipt.family} artifact`}>
    <header className="gormlinArtifact__header"><div><strong>{receipt.title}</strong><span>{receipt.family} · {formatArtifactSize(receipt.size)}{receipt.version > 1 ? ` · v${receipt.version}` : ''}</span><span className="gormlinArtifact__provenance">{artifactProvenance(receipt)}</span></div></header>
    {form !== 'card' && !error && <div className="gormlinArtifact__preview">
      {preview ? <ArtifactContent receipt={receipt} preview={preview} compact surface={surface} /> : <p role="status">Loading preview…</p>}
    </div>}
    {(error || actionError) && <p className="gormlinArtifact__error" role="alert">{error || actionError}</p>}
    {error && <button type="button" className="gormlinArtifact__retry" onClick={() => { setRetry((n) => n + 1); }}>Try again</button>}
    <footer className="gormlinArtifact__actions">
      <button type="button" onClick={onOpen}>Open</button>
      {download !== null && <a className="gormlinArtifact__button" href={download} download={receipt.filename || undefined}>Download</a>}
      <button type="button" onClick={() => {
        artifactOpened(receipt, 'chat', 'open_external');
        void client.openExternal(receipt).catch((cause: unknown) => {
          artifactFailure(receipt, cause, surface);
          setActionError(`${cause instanceof Error && cause.message ? cause.message : 'The file could not be opened.'} You can still download the file.`);
        });
      }}>Open in app</button>
    </footer>
  </article>;
}
