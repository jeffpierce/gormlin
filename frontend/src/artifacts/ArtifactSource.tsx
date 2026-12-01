import { useEffect, useState } from 'react';
import { HighlightedCode } from './ArtifactContent';
import { copyText, textCopied } from './artifactClipboard';
import { fetchSourceText } from './artifactSourceText';
import type { SourceText } from './artifactSourceText';
import { artifactFailure, formatArtifactSize } from './artifactHelpers';
import type { ArtifactSurfaceKind } from './artifactHelpers';
import type { ArtifactPreview, ArtifactReceipt } from './artifactTypes';
import { artifactImageSrc } from '../shell/transcriptToolResultParsing';

const LANGUAGE: Readonly<Record<string, string>> = { svg: 'xml', html: 'xml', mermaid: 'plaintext', markdown: 'markdown' };

/** Whether the viewer offers a Source toggle: the families that draw from text. */
export function hasSource(receipt: ArtifactReceipt): boolean { return receipt.family in LANGUAGE; }

/** The text an artifact is drawn from, with Copy. Markdown has it in the preview; markup and diagrams are read from their stored object, at most SOURCE_LIMIT of it. */
export function ArtifactSource({ receipt, preview, surface }: { receipt: ArtifactReceipt; preview: ArtifactPreview; surface: ArtifactSurfaceKind }) {
  const [source, setSource] = useState<SourceText | null>(preview.kind === 'text' ? { text: preview.text, truncated: preview.truncated }
    : preview.kind === 'object' && preview.source !== undefined ? { text: preview.source, truncated: false } : null);
  const [note, setNote] = useState('');
  const [copied, setCopied] = useState('');
  const uri = preview.kind === 'object' ? preview.uri : '';
  useEffect(() => {
    if (source !== null || uri === '') return undefined;
    let active = true;
    void fetchSourceText(artifactImageSrc(uri), { size: receipt.size }).then((body) => { if (active) setSource(body); })
      .catch((cause: unknown) => { if (active) setNote(artifactFailure(receipt, cause, surface)); });
    return () => { active = false; };
  }, [source, uri, receipt, surface]);
  if (note) return <p className="gormlinArtifact__error" role="alert">{note}</p>;
  if (source === null) return <p role="status">Loading source.</p>;
  return <div className="gormlinArtifact__source">
    <button type="button" onClick={() => { void copyText(source.text).then(() => { setCopied(textCopied(source.truncated, 'source')); }).catch((cause: unknown) => { setNote(artifactFailure(receipt, cause, surface)); }); }}>Copy source</button>
    {copied && <span role="status" className="gormlinArtifact__copied">{copied}</span>}
    {source.truncated && <p className="gormlinArtifact__note" role="status">Showing only the start of this {formatArtifactSize(receipt.size)} source. Download it for the rest.</p>}
    <HighlightedCode text={source.text} language={LANGUAGE[receipt.family] ?? 'plaintext'} />
  </div>;
}