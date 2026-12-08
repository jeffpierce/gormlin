import { useEffect, useMemo, useState } from 'react';
import type { ArtifactClient, ArtifactPreview, ArtifactReceipt } from './artifactTypes';
import { parseArtifactReceipt } from './artifactTypes';
import { artifactFailure, artifactLoaded, artifactPreviewArrived, artifactProvenance, artifactShown, formatArtifactSize } from './artifactHelpers';
import type { ArtifactSurfaceKind } from './artifactHelpers';
import { ArtifactContent, HighlightedCode } from './ArtifactContent';
import { ArtifactSource } from './ArtifactSource';
import { ArtifactToolbar } from './ArtifactToolbar';
import { artifactImageSrc } from '../shell/transcriptToolResultParsing';
import { TranscriptMarkdown } from '../shell/TranscriptMarkdown';

/** The whole artifact: full-size preview (zoom, PDF paging and page jump, slide strip, sheet windows), its source, copy and the file actions. */
export function ArtifactViewer({ receipt: selected, client, surface = 'artifacts_tab' }: { receipt: ArtifactReceipt; client: ArtifactClient; surface?: ArtifactSurfaceKind }) {
  const [receipt, setReceipt] = useState(selected);
  const [preview, setPreview] = useState<ArtifactPreview | null>(null);
  const [error, setError] = useState('');
  const [zoom, setZoom] = useState(1);
  const [slide, setSlide] = useState(0);
  const [wrap, setWrap] = useState(false);
  const [source, setSource] = useState(false);
  const [offset, setOffset] = useState(0);
  const [sheet, setSheet] = useState('');
  const [page, setPage] = useState(1);
  // A failed preview request can be asked again: retry bumps this, and the request effect runs once more.
  const [retry, setRetry] = useState(0);
  const [retryable, setRetryable] = useState(false);
  useEffect(() => { setReceipt(selected); setRetryable(false); setPreview(null); setError(''); setOffset(0); setSheet(''); setSlide(0); setPage(1); setSource(false); setZoom(1); }, [selected]);
  useEffect(() => {
    let active = true;
    void client.preview(receipt, { mode: 'full', row_offset: offset, page, ...(sheet ? { sheet } : {}) }).then((value) => {
      if (!active) return;
      setError(''); setRetryable(false);
      setPreview((prior) => value.kind === 'spreadsheet' && prior?.kind === 'spreadsheet' && offset > 0 && prior.sheet === value.sheet
        ? { ...value, row_offset: prior.row_offset, rows: [...prior.rows, ...value.rows], truncated: value.truncated }
        : value);
      if (value.kind === 'spreadsheet' && !sheet) setSheet(value.sheet);
      artifactShown(receipt, surface, 'viewer'); artifactPreviewArrived();
    }).catch((cause: unknown) => { if (active) { setError(artifactFailure(receipt, cause, surface, 'preview')); setRetryable(true); } });
    return () => { active = false; };
  }, [client, receipt, offset, sheet, page, surface, retry]);
  const tryAgain = (): void => { setError(''); setRetryable(false); setRetry((n) => n + 1); };
  const versions = useMemo(() => Array.from({ length: receipt.version }, (_, index) => receipt.version - index), [receipt.version]);
  async function switchVersion(version: number) {
    try { const next = parseArtifactReceipt(await client.read(receipt.id, version)); if (!next) throw new Error('receipt_invalid'); setReceipt(next); setPreview(null); setPage(1); setOffset(0); setSheet(''); setSource(false); }
    catch (cause) { setRetryable(false); setError(artifactFailure({ ...receipt, version }, cause, surface)); }
  }
  async function more(options: { sheet?: string; row_offset?: number }) {
    setSheet(options.sheet ?? sheet); setOffset(options.row_offset ?? 0);
    if ((options.row_offset ?? 0) === 0) setPreview(null);
  }
  const actionFailed = (cause: unknown): void => { setRetryable(false); setError(`${cause instanceof Error && cause.message ? cause.message : 'That could not be done.'} You can still download the file.`); artifactFailure(receipt, cause, surface); };
  const codePreview = preview?.kind === 'text' && receipt.family === 'code' ? preview : null;
  const body = !preview ? (error ? null : <p role="status">Loading artifact preview…</p>)
    : source ? <ArtifactSource receipt={receipt} preview={preview} surface={surface} />
      : codePreview ? <div className={wrap ? 'gormlinArtifact__wrapped' : ''}>
        <ol className="gormlinArtifact__lineNumbers" aria-hidden="true">{codePreview.text.replace(/\n$/, '').split('\n').map((_, index) => <li key={index}>{index + 1}</li>)}</ol>
        <HighlightedCode text={codePreview.text} language={codePreview.language || receipt.language} />
      </div> : preview.kind === 'text' && receipt.family === 'markdown'
        ? <div className="gormlinArtifact__text"><TranscriptMarkdown text={preview.text} /></div>
        : preview.kind === 'pdf' ? <div className="gormlinArtifact__pages gormlinArtifact__pages--zoom">{preview.pages.map((uri, index) =>
          <img key={uri} loading="lazy" style={{ width: `${zoom * 100}%`, maxWidth: 'none', maxHeight: 'none' }} src={artifactImageSrc(uri)} alt={`PDF page ${preview.first_page + index}`} onLoad={() => { artifactLoaded('page_image_load_failed'); }} onError={() => { artifactFailure(receipt, 'page_image_load_failed', surface); }} />)}</div>
          : preview.kind === 'presentation' ? <Presentation preview={preview} slide={slide} onSelect={setSlide} title={receipt.title} receipt={receipt} surface={surface} />
            : <ArtifactContent receipt={receipt} preview={preview} surface={surface} onPreview={(options) => more(options)} />;
  return <section className="gormlinArtifact gormlinArtifact--viewer" data-artifact-family={receipt.family} aria-label="Artifact viewer">
    {/* The version picker sits on the title's line, not at the far edge of the viewer. */}
    <header className="gormlinArtifact__header"><div><span className="gormlinArtifact__titleLine"><strong>{receipt.title}</strong>
      <label className="gormlinArtifact__version">Version <select aria-label="Artifact version" value={receipt.version} onChange={(event) => { void switchVersion(Number(event.target.value)); }}>
        {versions.map((version) => <option key={version} value={version}>v{version}</option>)}</select></label></span>
      <span>{receipt.filename} · {formatArtifactSize(receipt.size)} · {receipt.family}</span><span className="gormlinArtifact__provenance">{artifactProvenance(receipt)}</span></div></header>
    <ArtifactToolbar receipt={receipt} preview={preview} client={client} zoom={zoom} onZoom={setZoom} page={page} onPage={setPage} source={source} onSource={setSource}
      wrap={wrap} onWrap={setWrap} slide={slide} onSlide={setSlide} onFailure={actionFailed} />
    {error && <p className="gormlinArtifact__error" role="alert">{error}</p>}
    {error && retryable && <button type="button" className="gormlinArtifact__retry" onClick={tryAgain}>Try again</button>}
    {preview?.kind === 'text' && preview.truncated && <p className="gormlinArtifact__note" role="status">Showing only the start of this {formatArtifactSize(receipt.size)} file. Download it for the rest.</p>}
    {/* CSS zoom scales whatever the family drew; PDF pages scale by width instead. */}
    <div className="gormlinArtifact__viewerBody" style={receipt.family === 'pdf' || source ? undefined : { zoom }}>{body}</div>
  </section>;
}
function Presentation({ preview, slide, onSelect, title, receipt, surface }: { preview: Extract<ArtifactPreview,{kind:'presentation'}>; slide: number; onSelect:(slide:number)=>void; title:string; receipt:ArtifactReceipt; surface: ArtifactSurfaceKind }) {
  return <div className="gormlinArtifact__presentation">
    {preview.fidelity === 'approximate' && <p className="gormlinArtifact__note">Approximate preview{preview.notes.length ? `: ${preview.notes.join(' ')}` : '.'}</p>}
    {preview.slides[slide] ? <img className="gormlinArtifact__image" src={artifactImageSrc(preview.slides[slide])} alt={`${title}, slide ${slide + 1}`} onLoad={() => { artifactLoaded('slide_image_load_failed'); }} onError={() => { artifactFailure(receipt, 'slide_image_load_failed', surface); }} /> : <p>No slides to preview.</p>}
    <div className="gormlinArtifact__thumbnails" aria-label="Slide thumbnails">{preview.slides.map((uri,index) =>
      <button key={index} type="button" aria-label={`Show slide ${index + 1}`} aria-current={slide === index} onClick={() => onSelect(index)}><img loading="lazy" src={artifactImageSrc(uri)} alt="" onLoad={() => { artifactLoaded('slide_thumbnail_load_failed'); }} onError={() => { artifactFailure(receipt, 'slide_thumbnail_load_failed', surface); }} /></button>)}</div>
  </div>;
}
