import { useCallback, useEffect, useRef, useState } from 'react';
import { TranscriptMarkdown } from '../shell/TranscriptMarkdown';
import { artifactPreviewDocument } from '../shell/artifactDocument';
import { artifactImageSrc } from '../shell/transcriptToolResultParsing';
import type { ArtifactClient, ArtifactPreview, ArtifactReceipt } from './artifactTypes';
import { artifactFailure } from './artifactHelpers';
import type { ArtifactSurfaceKind } from './artifactHelpers';
import { hljs } from './artifactHighlight';
import { ArtifactSpreadsheet } from './ArtifactSpreadsheet';
import { archiveSummary } from './archiveSummary';
import { useArtifactFrame } from './artifactFrame';

type Fail = (cause: unknown) => string;

export function HighlightedCode({ text, language }: { text: string; language: string }) {
  const valid = hljs.getLanguage(language) ? language : 'plaintext';
  const value = valid === 'plaintext' ? escapeHTML(text) : hljs.highlight(text, { language: valid }).value;
  return <pre className="gormlinArtifact__code" tabIndex={0}><code className={`hljs language-${valid}`} dangerouslySetInnerHTML={{ __html: value }} /></pre>;
}
function escapeHTML(text: string): string { return text.replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char] ?? char); }

/**
 * The sandboxed page for markup an artifact (or its document preview) authored: scripts may run, but the document's own CSP
 * (artifactPreviewDocument) allows no network, no frames and no navigation. A page script error or a blocked navigation
 * is said above the page, logged with its cause, and Download stays available.
 */
export function Frame({ html, title, kind = 'html', fail }: { html: string; title: string; kind?: 'html' | 'svg'; fail: Fail }) {
  const frame = useRef<HTMLIFrameElement>(null);
  const [scriptNote, setScriptNote] = useState('');
  const { name, note: blockedNote } = useArtifactFrame(fail);
  useEffect(() => {
    const onMessage = (event: MessageEvent): void => {
      if (event.source !== frame.current?.contentWindow || event.data?.type !== 'gormlin-artifact-error') return;
      fail('page_script_exception'); setScriptNote('The artifact page reported a script error. You can still download the file.');
    };
    window.addEventListener('message', onMessage);
    return () => { window.removeEventListener('message', onMessage); };
  }, [fail]);
  const note = blockedNote || scriptNote;
  return <>{note && <p role="alert">{note}</p>}<iframe ref={frame} className="gormlinArtifact__frame" title={title} name={name} sandbox="allow-scripts" referrerPolicy="no-referrer" srcDoc={artifactPreviewDocument(html, kind)} /></>;
}
function MediaObject({ preview, receipt, compact, fail }: { preview: Extract<ArtifactPreview, { kind: 'object' }>; receipt: ArtifactReceipt; compact: boolean; fail: Fail }) {
  const family = receipt.family; const title = receipt.title; const source = artifactImageSrc(preview.uri);
  if (family === 'image' || (family === 'svg' && compact && preview.source === undefined)) {
    // A chat card draws an SVG as a picture: nothing in it can run, and it scales to the card.
    return <img className="gormlinArtifact__image" src={source} alt={title} onError={() => { fail('image_load_failed'); }} />;
  }
  if (family === 'audio') return <audio controls preload="metadata" src={source} onError={() => { fail('audio_load_failed'); }}>Audio playback is unavailable.</audio>;
  if (family === 'video') return <video controls preload="metadata" src={source} onError={() => { fail('video_load_failed'); }}>Video playback is unavailable.</video>;
  return <RemoteMarkup source={source} inline={preview.source} family={family} title={title} fail={fail} />;
}
function RemoteMarkup({ source, inline, family, title, fail }: { source: string; inline?: string; family: string; title: string; fail: Fail }) {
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
  return <Frame html={html} title={title} kind={family === 'svg' ? 'svg' : 'html'} fail={fail} />;
}
function Mermaid({ source, title, fail }: { source: string; title: string; fail: Fail }) {
  const [svg, setSvg] = useState('');
  const [failed, setFailed] = useState(false);
  const { name, note } = useArtifactFrame(fail);
  useEffect(() => {
    let active = true;
    void import('mermaid').then(({ default: mermaid }) => {
      mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'neutral' });
      return mermaid.render(`artifact-${Math.random().toString(36).slice(2)}`, source);
    }).then((result) => { if (active) setSvg(result.svg); }).catch((cause: unknown) => { if (active) { fail(cause); setFailed(true); } });
    return () => { active = false; };
  }, [source, fail]);
  if (failed) return <p role="alert">Diagram could not be rendered. You can still download the file.</p>;
  return svg ? <>{note && <p role="alert">{note}</p>}<iframe className="gormlinArtifact__frame" title={title} name={name} sandbox="" referrerPolicy="no-referrer" srcDoc={artifactPreviewDocument(svg, 'svg')} /></> : <p role="status">Rendering diagram…</p>;
}

export function ArtifactContent({ receipt, preview, compact = false, surface = 'chat', onPreview }: {
  receipt: ArtifactReceipt; preview: ArtifactPreview; client?: ArtifactClient; compact?: boolean; surface?: ArtifactSurfaceKind;
  onPreview?: (options: { sheet?: string; row_offset?: number }) => Promise<void>;
}) {
  // Stable, so the effects that report through it do not run again on every redraw.
  const fail: Fail = useCallback((cause) => artifactFailure(receipt, cause, surface), [receipt, surface]);
  const maxLines = compact ? 12 : undefined;
  const note = 'fidelity' in preview && preview.fidelity === 'approximate' ? <p className="gormlinArtifact__note">Approximate preview{preview.notes.length ? `: ${preview.notes.join(' ')}` : '.'}</p> : null;
  let body;
  switch (preview.kind) {
    case 'object': body = <MediaObject preview={preview} receipt={receipt} compact={compact} fail={fail} />; break;
    case 'text': {
      const lines = preview.text.split('\n');
      const text = maxLines ? lines.slice(0, maxLines).join('\n') : preview.text;
      // A card that stops at 12 lines, or at what the host sent, says so.
      const more = compact && ((maxLines !== undefined && lines.length > maxLines) || preview.truncated) ? <span className="gormlinArtifact__more" aria-label="More not shown">…</span> : null;
      body = receipt.family === 'markdown' ? <div className="gormlinArtifact__text"><TranscriptMarkdown text={text} /></div>
        : receipt.family === 'code' ? <HighlightedCode text={text} language={preview.language || receipt.language} />
          : <pre className="gormlinArtifact__plain">{text}</pre>;
      if (more) body = <>{body}{more}</>;
      break;
    }
    case 'pdf': body = <div className="gormlinArtifact__pages">{preview.pages.slice(0, compact ? 1 : undefined).map((uri, index) =>
      <img key={uri} loading="lazy" src={artifactImageSrc(uri)} alt={`Page ${preview.first_page + index}`} onError={() => { fail('page_image_load_failed'); }} />)}</div>; break;
    case 'spreadsheet': body = <ArtifactSpreadsheet preview={preview} compact={compact} onPreview={onPreview} />; break;
    case 'document': body = <div>{note}<Frame html={preview.html} title={receipt.title} fail={fail} />{preview.images.map((uri) => <img key={uri} loading="lazy" src={artifactImageSrc(uri)} alt="Document image" onError={() => { fail('document_image_load_failed'); }} />)}</div>; break;
    case 'presentation': body = preview.slides[0] ? <div>{note}<img className="gormlinArtifact__image" loading="lazy" src={artifactImageSrc(preview.slides[0])} alt={`${receipt.title}, slide 1`} onError={() => { fail('slide_image_load_failed'); }} /></div> : <p>No slides to preview.</p>; break;
    case 'archive': body = <div className="gormlinArtifact__archive"><strong>{archiveSummary(preview)}</strong><ul>{preview.entries.map((entry) => <li key={entry.name}>{entry.name} <small>{entry.size.toLocaleString()} B</small></li>)}</ul></div>; break;
    case 'file': body = <p>Preview is unavailable for this file type.</p>; break;
  }
  return <div className={`gormlinArtifact__content${compact ? ' gormlinArtifact__content--compact' : ''}`}>{body}</div>;
}
