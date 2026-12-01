import { useEffect, useRef, useState } from 'react';
import hljs from 'highlight.js/lib/core';
import go from 'highlight.js/lib/languages/go';
import javascript from 'highlight.js/lib/languages/javascript';
import typescript from 'highlight.js/lib/languages/typescript';
import json from 'highlight.js/lib/languages/json';
import python from 'highlight.js/lib/languages/python';
import css from 'highlight.js/lib/languages/css';
import xml from 'highlight.js/lib/languages/xml';
import { TranscriptMarkdown } from '../shell/TranscriptMarkdown';
import { artifactPreviewDocument } from '../shell/artifactDocument';
import { artifactImageSrc } from '../shell/transcriptToolResultParsing';
import type { ArtifactClient, ArtifactPreview, ArtifactReceipt } from './artifactTypes';
import { artifactFailure } from './artifactHelpers';

hljs.registerLanguage('go', go); hljs.registerLanguage('javascript', javascript); hljs.registerLanguage('js', javascript);
hljs.registerLanguage('typescript', typescript); hljs.registerLanguage('ts', typescript); hljs.registerLanguage('json', json);
hljs.registerLanguage('python', python); hljs.registerLanguage('py', python); hljs.registerLanguage('css', css);
hljs.registerLanguage('html', xml); hljs.registerLanguage('xml', xml);

export function HighlightedCode({ text, language }: { text: string; language: string }) {
  const valid = hljs.getLanguage(language) ? language : 'plaintext';
  const value = valid === 'plaintext' ? escapeHTML(text) : hljs.highlight(text, { language: valid }).value;
  return <pre className="gormlinArtifact__code" tabIndex={0}><code className={`hljs language-${valid}`} dangerouslySetInnerHTML={{ __html: value }} /></pre>;
}
function escapeHTML(text: string): string { return text.replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char] ?? char); }
function Frame({ html, title, kind = 'html', receipt }: { html: string; title: string; kind?: 'html' | 'svg'; receipt: ArtifactReceipt }) {
  const frame = useRef<HTMLIFrameElement>(null); const [error, setError] = useState(false);
  useEffect(() => { const onMessage = (event: MessageEvent) => {
    if (event.source !== frame.current?.contentWindow || event.data?.type !== 'gormlin-artifact-error') return;
    artifactFailure(receipt, 'page_script_exception'); setError(true);
  }; window.addEventListener('message', onMessage); return () => window.removeEventListener('message', onMessage); }, [receipt]);
  return <>{error && <p role="alert">This preview could not be shown. You can still download the file.</p>}<iframe ref={frame} className="gormlinArtifact__frame" title={title} sandbox="allow-scripts" referrerPolicy="no-referrer" srcDoc={artifactPreviewDocument(html, kind)} /></>;
}
function MediaObject({ uri, family, title, receipt }: { uri: string; family: string; title: string; receipt: ArtifactReceipt }) {
  const source = artifactImageSrc(uri);
  if (family === 'image') return <img className="gormlinArtifact__image" src={source} alt={title} onError={() => { artifactFailure(receipt, 'image_load_failed'); }} />;
  if (family === 'audio') return <audio controls preload="metadata" src={source} onError={() => { artifactFailure(receipt, 'audio_load_failed'); }}>Audio playback is unavailable.</audio>;
  if (family === 'video') return <video controls preload="metadata" src={source} onError={() => { artifactFailure(receipt, 'video_load_failed'); }}>Video playback is unavailable.</video>;
  return <RemoteMarkup source={source} family={family} title={title} receipt={receipt} />;
}
function RemoteMarkup({ source, family, title, receipt }: { source: string; family: string; title: string; receipt: ArtifactReceipt }) {
  const [html, setHtml] = useState('');
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState('');
  useEffect(() => {
    let active = true;
    void fetch(source).then((response) => { if (!response.ok) throw new Error(`http_${response.status}`); return response.text(); })
      .then((body) => { if (active) { setHtml(body); setLoaded(true); } }).catch((cause: unknown) => { if (active) setError(artifactFailure(receipt, cause)); });
    return () => { active = false; };
  }, [source, receipt]);
  if (error) return <p role="alert">{error}</p>;
  if (!loaded) return <p role="status">Loading preview…</p>;
  if (family === 'mermaid') return <Mermaid source={html} title={title} receipt={receipt} />;
  return <Frame html={html} title={title} kind={family === 'svg' ? 'svg' : 'html'} receipt={receipt} />;
}
function Mermaid({ source, title, receipt }: { source: string; title: string; receipt: ArtifactReceipt }) {
  const [svg, setSvg] = useState('');
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let active = true;
    void import('mermaid').then(({ default: mermaid }) => {
      mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'neutral' });
      return mermaid.render(`artifact-${Math.random().toString(36).slice(2)}`, source);
    }).then((result) => { if (active) setSvg(result.svg); }).catch((cause: unknown) => { if (active) { artifactFailure(receipt, cause); setFailed(true); } });
    return () => { active = false; };
  }, [source]);
  if (failed) return <p role="alert">Diagram could not be rendered.</p>;
  return svg ? <iframe className="gormlinArtifact__frame" title={title} sandbox="" referrerPolicy="no-referrer" srcDoc={artifactPreviewDocument(svg, 'svg')} /> : <p role="status">Rendering diagram…</p>;
}

export function ArtifactContent({ receipt, preview, client, compact = false, onPreview }: {
  receipt: ArtifactReceipt; preview: ArtifactPreview; client: ArtifactClient; compact?: boolean;
  onPreview?: (options: { sheet?: string; row_offset?: number }) => Promise<void>;
}) {
  const maxLines = compact ? 12 : undefined;
  const note = 'fidelity' in preview && preview.fidelity === 'approximate' ? <p className="gormlinArtifact__note">Approximate preview{preview.notes.length ? `: ${preview.notes.join(' ')}` : '.'}</p> : null;
  let body;
  switch (preview.kind) {
    case 'object': body = <MediaObject uri={preview.uri} family={receipt.family} title={receipt.title} receipt={receipt} />; break;
    case 'text': {
      const text = maxLines ? preview.text.split('\n').slice(0, maxLines).join('\n') : preview.text;
      body = receipt.family === 'markdown' ? <div className="gormlinArtifact__text"><TranscriptMarkdown text={text} /></div>
        : receipt.family === 'code' ? <HighlightedCode text={text} language={preview.language || receipt.language} />
          : <pre className="gormlinArtifact__plain">{text}</pre>;
      break;
    }
    case 'pdf': body = <div className="gormlinArtifact__pages">{preview.pages.slice(0, compact ? 1 : undefined).map((uri, index) =>
      <img key={uri} loading="lazy" src={artifactImageSrc(uri)} alt={`Page ${index + 1}`} onError={() => { artifactFailure(receipt, 'page_image_load_failed'); }} />)}</div>; break;
    case 'spreadsheet': body = <Spreadsheet preview={preview} compact={compact} onPreview={onPreview} />; break;
    case 'document': body = <div>{note}<Frame html={preview.html} title={receipt.title} receipt={receipt} />{preview.images.map((uri) => <img key={uri} loading="lazy" src={artifactImageSrc(uri)} alt="Document image" onError={() => { artifactFailure(receipt, 'document_image_load_failed'); }} />)}</div>; break;
    case 'presentation': body = preview.slides[0] ? <div>{note}<img className="gormlinArtifact__image" loading="lazy" src={artifactImageSrc(preview.slides[0])} alt={`${receipt.title}, slide 1`} onError={() => { artifactFailure(receipt, 'slide_image_load_failed'); }} /></div> : <p>No slides to preview.</p>; break;
    case 'archive': body = <div className="gormlinArtifact__archive"><strong>{preview.entries.length} entries</strong><ul>{preview.entries.slice(0, compact ? 5 : undefined).map((entry) => <li key={entry.name}>{entry.name} <small>{entry.size.toLocaleString()} B</small></li>)}</ul></div>; break;
    case 'file': body = <p>Preview is unavailable for this file type.</p>; break;
  }
  return <div className={`gormlinArtifact__content${compact ? ' gormlinArtifact__content--compact' : ''}`}>{body}</div>;
}
function Spreadsheet({ preview, compact, onPreview }: { preview: Extract<ArtifactPreview, {kind:'spreadsheet'}>; compact: boolean; onPreview?: (options: {sheet?: string; row_offset?: number}) => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  async function more() { if (!onPreview || busy || !preview.truncated) return; setBusy(true); try { await onPreview({ sheet: preview.sheet, row_offset: preview.row_offset + preview.rows.length }); } finally { setBusy(false); } }
  return <div className="gormlinArtifact__sheetWrap"><div className="gormlinArtifact__sheetTabs" role="tablist" aria-label="Spreadsheet sheets">{preview.sheets.map((sheet) =>
    <button type="button" role="tab" aria-selected={sheet.name === preview.sheet} key={sheet.name} onClick={() => { void onPreview?.({ sheet: sheet.name, row_offset: 0 }); }}>{sheet.name}</button>)}</div>
    <div className="gormlinArtifact__sheetScroll" tabIndex={0} onScroll={(event) => { const node = event.currentTarget; if (!compact && node.scrollTop + node.clientHeight >= node.scrollHeight - 80) void more(); }}>
      <table><thead><tr>{Array.from({length: preview.col_count}, (_, col) => <th key={col}>{col + 1}</th>)}</tr></thead><tbody>{preview.rows.slice(0, compact ? 10 : undefined).map((row, index) =>
        <tr key={preview.row_offset + index}><th>{preview.row_offset + index + 1}</th>{row.map((cell, col) => <td key={col}>{cell}</td>)}</tr>)}</tbody></table>
    </div>{busy && <span role="status">Loading more rows…</span>}
  </div>;
}
