import { useEffect, useState } from 'react';
import { HighlightedCode } from './ArtifactContent';
import { copyText } from './artifactClipboard';
import { artifactFailure } from './artifactHelpers';
import type { ArtifactSurfaceKind } from './artifactHelpers';
import type { ArtifactPreview, ArtifactReceipt } from './artifactTypes';
import { artifactImageSrc } from '../shell/transcriptToolResultParsing';

const LANGUAGE: Readonly<Record<string, string>> = { svg: 'xml', html: 'xml', mermaid: 'plaintext', markdown: 'markdown' };

/** Whether the viewer offers a Source toggle: the families that draw from text. */
export function hasSource(receipt: ArtifactReceipt): boolean { return receipt.family in LANGUAGE; }

/** The text an artifact is drawn from, with Copy. Markdown has it in the preview; markup and diagrams are read from their stored object. */
export function ArtifactSource({ receipt, preview, surface }: { receipt: ArtifactReceipt; preview: ArtifactPreview; surface: ArtifactSurfaceKind }) {
  const [text, setText] = useState(preview.kind === 'text' ? preview.text : preview.kind === 'object' ? preview.source ?? null : null);
  const [note, setNote] = useState('');
  const uri = preview.kind === 'object' ? preview.uri : '';
  useEffect(() => {
    if (text !== null || uri === '') return undefined;
    let active = true;
    void fetch(artifactImageSrc(uri)).then((response) => { if (!response.ok) throw new Error(`http_${response.status}`); return response.text(); })
      .then((body) => { if (active) setText(body); }).catch((cause: unknown) => { if (active) setNote(artifactFailure(receipt, cause, surface)); });
    return () => { active = false; };
  }, [text, uri, receipt, surface]);
  if (note) return <p className="gormlinArtifact__error" role="alert">{note}</p>;
  if (text === null) return <p role="status">Loading source…</p>;
  return <div className="gormlinArtifact__source">
    <button type="button" onClick={() => { void copyText(text).catch((cause: unknown) => { setNote(artifactFailure(receipt, cause, surface)); }); }}>Copy source</button>
    <HighlightedCode text={text} language={LANGUAGE[receipt.family] ?? 'plaintext'} />
  </div>;
}
