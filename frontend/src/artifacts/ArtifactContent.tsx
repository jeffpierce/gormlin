import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from 'react';
import { TranscriptMarkdown } from '../shell/TranscriptMarkdown';
import { artifactPreviewDocument } from '../shell/artifactDocument';
import { artifactImageSrc } from '../shell/transcriptToolResultParsing';
import type { ArtifactClient, ArtifactPreview, ArtifactReceipt } from './artifactTypes';
import { artifactFrameContrast, artifactFailure, artifactLoaded } from './artifactHelpers';
import type { ArtifactSurfaceKind, FrameContrast } from './artifactHelpers';
import { hljs } from './artifactHighlight';
import { ArtifactSpreadsheet } from './ArtifactSpreadsheet';
import { archiveSummary } from './archiveSummary';
import { useArtifactFrame } from './artifactFrame';
import { artifactFrameTheme, svgNaturalSize } from './artifactFrameTheme';
import { createFrameGate, parseFrameMessage } from './artifactFrameGate';

type Fail = (cause: unknown) => string;
/** The page lifted colors to 4.5:1 on the app's surface, or its check threw (artifactFrameScript). */
type Lifted = (report: FrameContrast) => void;

export function HighlightedCode({ text, language }: { text: string; language: string }) {
  const valid = hljs.getLanguage(language) ? language : 'plaintext';
  const value = valid === 'plaintext' ? escapeHTML(text) : hljs.highlight(text, { language: valid }).value;
  return <pre className="gormlinArtifact__code" tabIndex={0}><code className={`hljs language-${valid}`} dangerouslySetInnerHTML={{ __html: value }} /></pre>;
}
function escapeHTML(text: string): string { return text.replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char] ?? char); }

/**
 * The sandboxed page for markup an artifact (or its document preview) authored: scripts may run, but the document's own CSP
 * (artifactPreviewDocument) allows no network, no frames and no navigation. A page script error or a blocked navigation
 * is said above the page, logged with its cause, and Download stays available. Colors the page lifted are logged too.
 */
export function Frame({ html, title, kind = 'html', fail, lifted }: { html: string; title: string; kind?: 'html' | 'svg' | 'document'; fail: Fail; lifted?: Lifted }) {
  const frame = useRef<HTMLIFrameElement>(null);
  const [scriptNote, setScriptNote] = useState('');
  const [height, setHeight] = useState<number | null>(null);
  // The page paints its own light body: it is shown as a page (border, margin, shadow) on the dark card, colors kept.
  const [paper, setPaper] = useState(false);
  const { name, note: blockedNote } = useArtifactFrame(fail);
  // The gate lives as long as the frame; it reaches the current callbacks through this ref.
  const report = useRef({ fail, lifted }); report.current = { fail, lifted };
  useEffect(() => {
    // Everything the page posts passes this frame's gate (artifactFrameGate): budgeted, deduplicated and rate-bound.
    const gate = createFrameGate(name, {
      // The page's own height: the frame fits it, up to its CSS max-height (then the page scrolls inside).
      size: (h) => { setHeight(Math.ceil(Math.max(48, h))); }, page: setPaper, log: (entry) => { report.current.lifted?.(entry); },
      scriptError: () => { report.current.fail('page_script_exception'); setScriptNote('The artifact page reported a script error. You can still download the file.'); },
    });
    const onMessage = (event: MessageEvent): void => {
      if (event.source !== frame.current?.contentWindow) return;
      const message = parseFrameMessage(event.data); if (message) gate.accept(message);
    };
    window.addEventListener('message', onMessage);
    return () => { window.removeEventListener('message', onMessage); gate.dispose(); };
  }, [name]);
  const doc = useMemo(() => artifactPreviewDocument(html, kind, artifactFrameTheme()), [html, kind]);
  const style = kind === 'svg' ? drawingFrameStyle(html) : height === null ? undefined : { height };
  const note = blockedNote || scriptNote;
  return <>{note && <p role="alert">{note}</p>}<iframe ref={frame} className={`gormlinArtifact__frame${kind === 'svg' ? ' gormlinArtifact__frame--drawing' : ''}${paper ? ' gormlinArtifact__frame--page' : ''}`} style={style} title={title} name={name} sandbox="allow-scripts" referrerPolicy="no-referrer" srcDoc={doc} /></>;
}
/** A drawing's frame takes the drawing's shape: its natural size, scaled down to the width and the max height it has. */
function drawingFrameStyle(markup: string): CSSProperties | undefined {
  const size = svgNaturalSize(markup);
  return size ? { width: `min(100%, ${size.width}px)`, aspectRatio: `${size.width} / ${size.height}`, height: 'auto' } : undefined;
}
function MediaObject({ preview, receipt, compact, fail, lifted }: { preview: Extract<ArtifactPreview, { kind: 'object' }>; receipt: ArtifactReceipt; compact: boolean; fail: Fail; lifted: Lifted }) {
  const family = receipt.family; const title = receipt.title; const source = artifactImageSrc(preview.uri);
  if (family === 'image' || (family === 'svg' && compact && preview.source === undefined)) {
    // A chat card draws an SVG as a picture: nothing in it can run, and it scales to the card.
    return <img className="gormlinArtifact__image" src={source} alt={title} onLoad={() => { artifactLoaded('image_load_failed'); }} onError={() => { fail('image_load_failed'); }} />;
  }
  if (family === 'audio') return <audio controls preload="metadata" src={source} onLoadedMetadata={() => { artifactLoaded('audio_load_failed'); }} onError={() => { fail('audio_load_failed'); }}>Audio playback is unavailable.</audio>;
  if (family === 'video') return <video controls preload="metadata" src={source} onLoadedMetadata={() => { artifactLoaded('video_load_failed'); }} onError={() => { fail('video_load_failed'); }}>Video playback is unavailable.</video>;
  return <RemoteMarkup source={source} inline={preview.source} family={family} title={title} fail={fail} lifted={lifted} />;
}
function RemoteMarkup({ source, inline, family, title, fail, lifted }: { source: string; inline?: string; family: string; title: string; fail: Fail; lifted: Lifted }) {
  const [html, setHtml] = useState(inline ?? '');
  const [loaded, setLoaded] = useState(inline !== undefined);
  const [error, setError] = useState('');
  useEffect(() => {
    if (inline !== undefined) { setHtml(inline); setLoaded(true); return undefined; }
    let active = true;
    void fetch(source).then((response) => { if (!response.ok) throw new Error(`http_${response.status}`); return response.text(); })
      .then((body) => { if (active) { setHtml(body); setLoaded(true); } }).catch((cause: unknown) => { if (active) setError(fail(cause)); });
    return () => { active = false; };
  }, [source, inline, fail]);
  if (error) return <p role="alert">{error}</p>;
  if (!loaded) return <p role="status">Loading preview…</p>;
  if (family === 'mermaid') return <Mermaid source={html} title={title} fail={fail} />;
  return <Frame html={html} title={title} kind={family === 'svg' ? 'svg' : 'html'} fail={fail} lifted={lifted} />;
}
function Mermaid({ source, title, fail }: { source: string; title: string; fail: Fail }) {
  const [svg, setSvg] = useState('');
  const [failed, setFailed] = useState(false);
  const { name, note } = useArtifactFrame(fail);
  useEffect(() => {
    let active = true;
    void import('mermaid').then(({ default: mermaid }) => {
      // A rejected import is the script not loading (ERROR once per page load); a rejected render is this diagram's source (fallout).
      // The dark theme: light labels and lines on the app's surface (neutral drew black on the dark frame). Its edge-label
      // chip (#585858 under #ccc text, 4.4:1) is darkened to pass AA.
      mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'dark', themeVariables: { edgeLabelBackground: '#2b2f36' } });
      return mermaid.render(`artifact-${Math.random().toString(36).slice(2)}`, source);
    }, (cause: unknown) => { throw Object.assign(new Error('mermaid_script_load_failed'), { detail: cause instanceof Error ? cause.message : String(cause) }); }).then((result) => { if (active) setSvg(result.svg); }).catch((cause: unknown) => { if (active) { fail(cause); setFailed(true); } });
    return () => { active = false; };
  }, [source, fail]);
  if (failed) return <p role="alert">Diagram could not be rendered. You can still download the file.</p>;
  return svg ? <>{note && <p role="alert">{note}</p>}<iframe className="gormlinArtifact__frame gormlinArtifact__frame--drawing" style={drawingFrameStyle(svg)} title={title} name={name} sandbox="" referrerPolicy="no-referrer" srcDoc={artifactPreviewDocument(svg, 'svg')} /></> : <p role="status">Rendering diagram…</p>;
}

/**
 * The first max lines of a markdown card, cut so no code fence is left open: a fence the cut leaves open with code in
 * it is closed there, and one that opens with nothing in it yet is left out, so the card never draws an empty code
 * block with Copy.
 */
export function markdownHead(lines: readonly string[], max: number): string {
  const head = lines.slice(0, max);
  let openAt = -1; let fence = '';
  for (let at = 0; at < head.length; at += 1) {
    const m = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(head[at].replace(/\r$/, ''));
    if (!m) continue;
    if (openAt < 0) { if (!(m[1][0] === '`' && m[2].includes('`'))) { openAt = at; fence = m[1]; } }
    else if (m[1][0] === fence[0] && m[1].length >= fence.length && m[2].trim() === '') openAt = -1;
  }
  if (openAt < 0) return head.join('\n');
  return head.slice(openAt + 1).some((line) => line.trim() !== '') ? [...head, fence].join('\n') : head.slice(0, openAt).join('\n').trimEnd();
}

export function ArtifactContent({ receipt, preview, compact = false, surface = 'chat', onPreview }: {
  receipt: ArtifactReceipt; preview: ArtifactPreview; client?: ArtifactClient; compact?: boolean; surface?: ArtifactSurfaceKind;
  onPreview?: (options: { sheet?: string; row_offset?: number }) => Promise<void>;
}) {
  // Stable, so the effects that report through it do not run again on every redraw.
  const fail: Fail = useCallback((cause) => artifactFailure(receipt, cause, surface), [receipt, surface]);
  const lifted: Lifted = useCallback((report) => { artifactFrameContrast(receipt, surface, report); }, [receipt, surface]);
  const maxLines = compact ? 12 : undefined;
  const note = 'fidelity' in preview && preview.fidelity === 'approximate' ? <p className="gormlinArtifact__note">Approximate preview{preview.notes.length ? `: ${preview.notes.join(' ')}` : '.'}</p> : null;
  let body;
  switch (preview.kind) {
    case 'object': body = <MediaObject preview={preview} receipt={receipt} compact={compact} fail={fail} lifted={lifted} />; break;
    case 'text': {
      const lines = preview.text.split('\n');
      const text = !maxLines ? preview.text : receipt.family === 'markdown' ? markdownHead(lines, maxLines) : lines.slice(0, maxLines).join('\n');
      // A card that stops at 12 lines, or at what the host sent, says so.
      const more = compact && ((maxLines !== undefined && lines.length > maxLines) || preview.truncated) ? <span className="gormlinArtifact__more" aria-label="More not shown">…</span> : null;
      body = receipt.family === 'markdown' ? <div className="gormlinArtifact__text"><TranscriptMarkdown text={text} /></div>
        : receipt.family === 'code' ? <HighlightedCode text={text} language={preview.language || receipt.language} />
          : <pre className="gormlinArtifact__plain">{text}</pre>;
      if (more) body = <>{body}{more}</>;
      break;
    }
    case 'pdf': body = <div className="gormlinArtifact__pages">{preview.pages.slice(0, compact ? 1 : undefined).map((uri, index) =>
      <img key={uri} loading="lazy" src={artifactImageSrc(uri)} alt={`Page ${preview.first_page + index}`} onLoad={() => { artifactLoaded('page_image_load_failed'); }} onError={() => { fail('page_image_load_failed'); }} />)}</div>; break;
    case 'spreadsheet': body = <ArtifactSpreadsheet preview={preview} compact={compact} onPreview={onPreview} />; break;
    case 'document': body = <div>{note}<Frame html={preview.html} title={receipt.title} kind="document" fail={fail} lifted={lifted} />{preview.images.map((uri) => <img key={uri} loading="lazy" src={artifactImageSrc(uri)} alt="Document image" onLoad={() => { artifactLoaded('document_image_load_failed'); }} onError={() => { fail('document_image_load_failed'); }} />)}</div>; break;
    case 'presentation': body = preview.slides[0] ? <div>{note}<img className="gormlinArtifact__image" loading="lazy" src={artifactImageSrc(preview.slides[0])} alt={`${receipt.title}, slide 1`} onLoad={() => { artifactLoaded('slide_image_load_failed'); }} onError={() => { fail('slide_image_load_failed'); }} /></div> : <p>No slides to preview.</p>; break;
    case 'archive': body = <div className="gormlinArtifact__archive"><strong>{archiveSummary(preview)}</strong><ul>{preview.entries.map((entry, index) => <li key={`${index}:${entry.name}`}>{entry.name} <small>{entry.size.toLocaleString()} B</small></li>)}</ul></div>; break;
    case 'file': body = <p>Preview is unavailable for this file type.</p>; break;
  }
  return <div className={`gormlinArtifact__content${compact ? ' gormlinArtifact__content--compact' : ''}`}>{body}</div>;
}
