import { useState } from 'react';
import { copyImage, copyText, sheetAsTSV, tableCopied } from './artifactClipboard';
import type { ArtifactClient, ArtifactPreview, ArtifactReceipt } from './artifactTypes';
import { hasSource } from './ArtifactSource';

type Pdf = Extract<ArtifactPreview, { kind: 'pdf' }>;

/** Which families the zoom control applies to: everything drawn as a picture or page. */
export function isZoomable(family: string): boolean { return ['pdf', 'image', 'svg', 'mermaid', 'html', 'presentation'].includes(family); }

/** The viewer's controls for the artifact on screen. Every action that can fail reports through `onFailure`; Download stays whatever happens. */
export function ArtifactToolbar({ receipt, preview, client, zoom, onZoom, page, onPage, source, onSource, wrap, onWrap, slide, onSlide, onFailure }: {
  receipt: ArtifactReceipt; preview: ArtifactPreview | null; client: ArtifactClient;
  zoom: number; onZoom: (zoom: number) => void; page: number; onPage: (page: number) => void;
  source: boolean; onSource: (on: boolean) => void; wrap: boolean; onWrap: (on: boolean) => void;
  slide: number; onSlide: (slide: number) => void; onFailure: (cause: unknown) => void;
}) {
  const [jump, setJump] = useState('');
  const [copied, setCopied] = useState('');
  const download = client.downloadHref(receipt);
  const pdf: Pdf | null = preview?.kind === 'pdf' ? preview : null;
  const copy = (label: string, action: () => Promise<void>): void => { void action().then(() => { setCopied(label); }).catch(onFailure); };
  return <nav className="gormlinArtifact__toolbar" aria-label="Artifact controls">
    {pdf && <>
      <button type="button" onClick={() => onPage(Math.max(1, pdf.first_page - Math.max(1, pdf.pages.length)))} disabled={pdf.first_page <= 1}>Previous pages</button>
      <span>{pdf.pages.length > 0 ? `Pages ${pdf.first_page}–${pdf.first_page + pdf.pages.length - 1}` : 'No pages'} of {pdf.page_count}</span>
      <button type="button" onClick={() => onPage(pdf.first_page + Math.max(1, pdf.pages.length))} disabled={pdf.first_page + pdf.pages.length > pdf.page_count}>Next pages</button>
      <form onSubmit={(event) => { event.preventDefault(); const n = Math.floor(Number(jump)); if (Number.isFinite(n) && n >= 1 && n <= pdf.page_count) { onPage(n); setJump(''); } }}>
        <label>Go to page <input type="number" min={1} max={pdf.page_count} value={jump} onChange={(event) => setJump(event.target.value)} aria-label="Go to page" /></label><button type="submit">Go</button>
      </form></>}
    {isZoomable(receipt.family) && !source && <><button type="button" onClick={() => onZoom(Math.max(.5, Math.round((zoom - .1) * 10) / 10))} aria-label="Zoom out">−</button><span>{Math.round(zoom * 100)}%</span><button type="button" onClick={() => onZoom(Math.min(3, Math.round((zoom + .1) * 10) / 10))} aria-label="Zoom in">+</button><button type="button" onClick={() => onZoom(1)}>Reset zoom</button></>}
    {preview?.kind === 'presentation' && <><button type="button" onClick={() => onSlide(Math.max(0, slide - 1))} disabled={slide === 0}>Previous slide</button><span>Slide {slide + 1} of {preview.slides.length}</span><button type="button" onClick={() => onSlide(Math.min(preview.slides.length - 1, slide + 1))} disabled={slide >= preview.slides.length - 1}>Next slide</button></>}
    {hasSource(receipt) && <button type="button" onClick={() => onSource(!source)} aria-pressed={source}>{source ? 'Preview' : 'Source'}</button>}
    {preview?.kind === 'text' && receipt.family === 'code' && <button type="button" onClick={() => onWrap(!wrap)} aria-pressed={wrap}>Wrap lines</button>}
    {preview?.kind === 'text' && <button type="button" onClick={() => copy(preview.truncated ? 'Copied only the shown start of the text: the file is longer. Download it for the rest.' : 'Copied text.', () => copyText(preview.text))}>Copy</button>}
    {preview?.kind === 'object' && receipt.family === 'image' && <button type="button" onClick={() => copy('Copied image.', () => copyImage(preview.uri))}>Copy image</button>}
    {preview?.kind === 'spreadsheet' && <button type="button" onClick={() => copy(tableCopied(preview), () => copyText(sheetAsTSV(preview)))}>Copy table</button>}
    {copied && <span role="status" className="gormlinArtifact__copied">{copied}</span>}
    {download !== null && <a href={download} download={receipt.filename || undefined}>Download</a>}
    <button type="button" onClick={() => { void client.openExternal(receipt).catch(onFailure); }}>Open in app</button>
    <button type="button" onClick={() => { void client.reveal(receipt).catch(onFailure); }}>Reveal</button>
  </nav>;
}
