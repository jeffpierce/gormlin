import { useEffect, useState } from 'react';
import type { ArtifactClient, ArtifactPreview, ArtifactReceipt } from './artifactTypes';
import { artifactFailure, formatArtifactSize } from './artifactHelpers';
import { ArtifactContent } from './ArtifactContent';

export function ArtifactInline({ receipt, client, onOpen }: { receipt: ArtifactReceipt; client: ArtifactClient; onOpen: () => void }) {
  const [preview, setPreview] = useState<ArtifactPreview | null>(null);
  const [error, setError] = useState('');
  useEffect(() => {
    let active = true;
    void client.preview(receipt).then((value) => { if (active) setPreview(value); }).catch((cause: unknown) => {
      if (active) setError(artifactFailure(receipt, cause));
    });
    return () => { active = false; };
  }, [client, receipt]);
  const download = client.downloadHref(receipt);
  return <article className="gormlinArtifact gormlinArtifact--inline" aria-label={`${receipt.title}, ${receipt.family} artifact`}>
    <header className="gormlinArtifact__header"><div><strong>{receipt.title}</strong><span>{receipt.family} · {formatArtifactSize(receipt.size)}</span></div></header>
    <div className="gormlinArtifact__preview">
      {error ? <p role="alert">{error}</p> : preview ? <ArtifactContent receipt={receipt} preview={preview} client={client} compact />
        : <p role="status">Loading preview…</p>}
    </div>
    <footer className="gormlinArtifact__actions">
      <button type="button" onClick={onOpen}>Open</button>
      <a href={download} download={receipt.filename || undefined}>Download</a>
      <button type="button" onClick={() => { void client.openExternal(receipt).catch((cause: unknown) => setError(artifactFailure(receipt, cause))); }}>Open in app</button>
    </footer>
  </article>;
}
