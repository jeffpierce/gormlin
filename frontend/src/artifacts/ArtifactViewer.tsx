import { useEffect, useMemo, useState } from 'react';
import type { ArtifactClient, ArtifactPreview, ArtifactReceipt } from './artifactTypes';
import { parseArtifactReceipt } from './artifactTypes';
import { artifactFailure, formatArtifactSize } from './artifactHelpers';
import { ArtifactContent, HighlightedCode } from './ArtifactContent';
import { artifactImageSrc } from '../shell/transcriptToolResultParsing';
import { TranscriptMarkdown } from '../shell/TranscriptMarkdown';

export function ArtifactViewer({ receipt: selected, client }: { receipt: ArtifactReceipt; client: ArtifactClient }) {
  const [receipt, setReceipt] = useState(selected);
  const [preview, setPreview] = useState<ArtifactPreview | null>(null);
  const [error, setError] = useState('');
  const [zoom, setZoom] = useState(1);
  const [slide, setSlide] = useState(0);
  const [wrap, setWrap] = useState(false);
  const [offset, setOffset] = useState(0);
  const [sheet, setSheet] = useState('');
  useEffect(() => { setReceipt(selected); setPreview(null); setError(''); setOffset(0); setSheet(''); setSlide(0); }, [selected]);
  useEffect(() => {
    let active = true;
    void client.preview(receipt, { row_offset: offset, ...(sheet ? { sheet } : {}) }).then((value) => {
      if (!active) return;
      setPreview((prior) => value.kind === 'spreadsheet' && prior?.kind === 'spreadsheet' && offset > 0 && prior.sheet === value.sheet
        ? { ...value, row_offset: prior.row_offset, rows: [...prior.rows, ...value.rows], truncated: value.truncated }
        : value);
      if (value.kind === 'spreadsheet' && !sheet) setSheet(value.sheet);
    }).catch((cause: unknown) => { if (active) setError(artifactFailure(receipt, cause)); });
    return () => { active = false; };
  }, [client, receipt, offset, sheet]);
  const versions = useMemo(() => Array.from({ length: receipt.version }, (_, index) => receipt.version - index), [receipt.version]);
  async function switchVersion(version: number) {
    try { const next = parseArtifactReceipt(await client.read(receipt.id, version)); if (!next) throw new Error('receipt_invalid'); setReceipt(next); }
    catch (cause) { setError(artifactFailure(receipt, cause)); }
  }
  async function more(options: { sheet?: string; row_offset?: number }) {
    setSheet(options.sheet ?? sheet); setOffset(options.row_offset ?? 0);
    if ((options.row_offset ?? 0) === 0) setPreview(null);
  }
  async function copyCode(text: string) {
    try { await navigator.clipboard.writeText(text); }
    catch (cause) { setError(artifactFailure(receipt, cause)); }
  }
  const codePreview = preview?.kind === 'text' && receipt.family === 'code' ? preview : null;
  return <section className="gormlinArtifact gormlinArtifact--viewer" aria-label="Artifact viewer">
    <header className="gormlinArtifact__header"><div><strong>{receipt.title}</strong><span>{receipt.filename} · {formatArtifactSize(receipt.size)} · {receipt.family}</span></div>
      <label>Version <select aria-label="Artifact version" value={receipt.version} onChange={(event) => { void switchVersion(Number(event.target.value)); }}>
        {versions.map((version) => <option key={version} value={version}>v{version}</option>)}</select></label></header>
    <nav className="gormlinArtifact__toolbar" aria-label="Artifact controls">
      {receipt.family === 'pdf' && <><button type="button" onClick={() => setZoom(Math.max(.5, zoom - .1))} aria-label="Zoom out">−</button><span>{Math.round(zoom * 100)}%</span><button type="button" onClick={() => setZoom(Math.min(2, zoom + .1))} aria-label="Zoom in">+</button></>}
      {preview?.kind === 'presentation' && <><button type="button" onClick={() => setSlide(Math.max(0, slide - 1))} disabled={slide === 0}>Previous slide</button><span>Slide {slide + 1} of {preview.slides.length}</span><button type="button" onClick={() => setSlide(Math.min(preview.slides.length - 1, slide + 1))} disabled={slide >= preview.slides.length - 1}>Next slide</button></>}
      {codePreview && <><button type="button" onClick={() => setWrap(!wrap)} aria-pressed={wrap}>Wrap lines</button><button type="button" onClick={() => { void copyCode(codePreview.text); }}>Copy</button></>}
      <a href={client.downloadHref(receipt)} download={receipt.filename || undefined}>Download</a>
      <button type="button" onClick={() => { void client.openExternal(receipt).catch((cause: unknown) => setError(artifactFailure(receipt, cause))); }}>Open in app</button>
      <button type="button" onClick={() => { void client.reveal(receipt).catch((cause: unknown) => setError(artifactFailure(receipt, cause))); }}>Reveal</button>
    </nav>
    {error && <p className="gormlinArtifact__error" role="alert">{error}</p>}
    <div className="gormlinArtifact__viewerBody">
      {!preview ? <p role="status">Loading artifact preview…</p> : codePreview ? <div className={wrap ? 'gormlinArtifact__wrapped' : ''}>
        <ol className="gormlinArtifact__lineNumbers" aria-hidden="true">{codePreview.text.split('\n').map((_, index) => <li key={index}>{index + 1}</li>)}</ol>
        <HighlightedCode text={codePreview.text} language={codePreview.language || receipt.language} />
      </div> : preview.kind === 'text' && receipt.family === 'markdown'
        ? <div className="gormlinArtifact__text"><TranscriptMarkdown text={preview.text} /></div>
        : preview.kind === 'pdf' ? <div className="gormlinArtifact__pages">{preview.pages.map((uri, index) =>
          <img key={uri} loading="lazy" style={{ width: `${zoom * 100}%`, maxWidth: 'none', maxHeight: 'none' }} src={artifactImageSrc(uri)} alt={`PDF page ${index + 1}`} onError={() => { artifactFailure(receipt, 'page_image_load_failed'); }} />)}</div>
        : preview.kind === 'presentation' ? <Presentation preview={preview} slide={slide} onSelect={setSlide} title={receipt.title} receipt={receipt} />
          : <ArtifactContent receipt={receipt} preview={preview} client={client} onPreview={(options) => more(options)} />}
    </div>
  </section>;
}
function Presentation({ preview, slide, onSelect, title, receipt }: { preview: Extract<ArtifactPreview,{kind:'presentation'}>; slide: number; onSelect:(slide:number)=>void; title:string; receipt:ArtifactReceipt }) {
  return <div className="gormlinArtifact__presentation">
    {preview.fidelity === 'approximate' && <p className="gormlinArtifact__note">Approximate preview{preview.notes.length ? `: ${preview.notes.join(' ')}` : '.'}</p>}
    {preview.slides[slide] ? <img className="gormlinArtifact__image" src={artifactImageSrc(preview.slides[slide])} alt={`${title}, slide ${slide + 1}`} onError={() => { artifactFailure(receipt, 'slide_image_load_failed'); }} /> : <p>No slides to preview.</p>}
    <div className="gormlinArtifact__thumbnails" aria-label="Slide thumbnails">{preview.slides.map((uri,index) =>
      <button key={index} type="button" aria-label={`Show slide ${index + 1}`} aria-current={slide === index} onClick={() => onSelect(index)}><img loading="lazy" src={artifactImageSrc(uri)} alt="" onError={() => { artifactFailure(receipt, 'slide_thumbnail_load_failed'); }} /></button>)}</div>
  </div>;
}
