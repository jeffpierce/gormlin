import { useEffect, useMemo, useState } from 'react';
import type { ToolResultArtifactRef, ToolResultBlock } from './transcriptModel';
import { useAnnouncer } from './useAnnouncer';
import { useFocusRing } from '../primitives/focus';
import { VerifiedImageView } from './VerifiedImageView';
import { withoutUntrustedFrames } from './untrustedFrameText';
import { GeneratedImageView } from './GeneratedImageView';
import { prettyJSON, ToolResultStreams } from './ToolResultStreams';
import { rowStateChild, useTranscriptRowValue } from './TranscriptRowState';
import { artifactToolResult, type ArtifactToolResult } from './artifactDocument';
import { useArtifactSurface } from '../artifacts/artifactSurface';
import { objectDownloadURI, safeObjectURI } from './objectDownloadUri';

export { objectDownloadURI } from './objectDownloadUri';

function safeRemoteLink(uri: string): string | null {
  try { const parsed = new URL(uri); return parsed.protocol === 'http:' || parsed.protocol === 'https:' ? parsed.href : null; }
  catch { return null; }
}

function CopyJSON({ text, label }: { text: string; label: string }) {
  const { announce } = useAnnouncer(); const focusRing = useFocusRing({ className: 'toolCallRow__copyButton' });
  const [failed, setFailed] = useState(false);
  const copy = () => {
    if (typeof navigator === 'undefined' || !navigator.clipboard) { setFailed(true); announce('polite', `Could not copy ${label}.`); return; }
    navigator.clipboard.writeText(text).then(() => { setFailed(false); announce('polite', `Copied ${label}.`); }, () => { setFailed(true); announce('polite', `Could not copy ${label}.`); });
  };
  return <div className="toolCallRow__jsonBlock"><pre className="toolCallRow__jsonPre">{text}</pre><button {...focusRing} type="button" aria-label={`Copy ${label}`} onClick={copy}>Copy</button>{failed && <span>Copy failed.</span>}</div>;
}

// People read the content inside host security frames; the exact framed text
// stays in Technical details.
function SourceText({ text }: { text: string }) {
  return <pre className="toolCallRow__sourceText">{withoutUntrustedFrames(text)}</pre>;
}

/** Which artifact a result block names, so a result that carries the same artifact twice draws one card. */
function artifactKey(result: ArtifactToolResult | null): string {
  if (result === null) return '';
  return result.kind === 'ref' ? `${result.id || result.digest}:${result.version}` : `${result.receipt.digest}:${result.receipt.version}`;
}

function BlockView({ block, index, rowStateKey, conversationId, toolName, shownArtifact }: { block: ToolResultBlock; index: number; rowStateKey: string; conversationId?: string; toolName: string; shownArtifact: boolean }) {
  const [jsonOpen, setJsonOpen] = useTranscriptRowValue(rowStateKey, `tool.jsonBlock.${index}.open`, false);
  const artifactSurface = useArtifactSurface();
  const artifact = useMemo(() => block.kind === 'json' || block.kind === 'text' ? artifactToolResult(toolName, block.text) : null, [block, toolName]);
  if (artifact && artifactSurface && shownArtifact) return null; // an earlier block of this result already drew this artifact's card
  if (block.kind === 'text') return artifact && artifactSurface
    ? <div key={index} className="toolCallRow__artifact">{artifactSurface.renderCard(artifact)}</div> // a result history cut to a text block
    : <div key={index}><SourceText text={block.text} /></div>;
  if (block.kind === 'image') return block.generated
    ? <GeneratedImageView key={index} block={block} info={block.generated} rowStateKey={rowStateChild(rowStateKey, `block:${index}`)} presentationRowKey={rowStateKey} presentation={{ conversationId, source: 'generated' }} />
    : <div key={index} className="toolCallRow__sourceMedia"><VerifiedImageView image={{ uri: block.uri, mediaType: block.mediaType, size: block.size }} alt={block.filename || 'Tool result image'} rowStateKey={rowStateChild(rowStateKey, `block:${index}`)} presentationRowKey={rowStateKey} presentation={{ conversationId, source: 'tool' }} /></div>;
  if (block.kind === 'json') {
    if (artifact && artifactSurface) return <div key={index} className="toolCallRow__artifact">{artifactSurface.renderCard(artifact)}</div>;
    return <div key={index}><ToolResultStreams text={block.text} /><details className="toolCallRow__sourceJSON" open={jsonOpen}><summary onClick={(event) => { event.preventDefault(); setJsonOpen((value) => !value); }}>Structured result data</summary><CopyJSON text={prettyJSON(block.text)} label="structured result data" /></details></div>;
  }
  if (block.kind === 'audio') {
    const src = safeObjectURI(block.uri);
    return <div key={index} className="toolCallRow__sourceMedia">{block.text && <SourceText text={block.text} />}{src ? <audio controls preload="none" aria-label={block.filename || 'Audio result'} src={src} /> : <span>Audio result is retained but has no playable host object.</span>}</div>;
  }
  if (block.kind === 'document') {
    const href = objectDownloadURI(block.uri, block.filename);
    return <div key={index} className="toolCallRow__sourceMedia">{block.text && <SourceText text={block.text} />}{href ? <a className="toolCallRow__download" href={href} download={block.filename || true}>{block.filename || `Download ${block.mediaType || 'document'}`}</a> : <span>Document result is retained but has no downloadable host object.</span>}</div>;
  }
  if (block.kind === 'resource') {
    const href = objectDownloadURI(block.uri, block.filename);
    return <div key={index} className="toolCallRow__sourceResource">{block.text && <SourceText text={block.text} />}{href ? <a className="toolCallRow__download" href={href} download={block.filename || true}>{block.filename || 'Download resource'}</a> : !block.text && <span>Resource is retained but cannot be rendered here.</span>}</div>;
  }
  if (block.kind === 'resource_link') {
    const href = safeRemoteLink(block.uri);
    return <div key={index} className="toolCallRow__sourceResource">{href ? <a href={href} target="_blank" rel="noopener noreferrer">{block.text || href}</a> : <span>{block.text || 'Remote resource link'} (unsupported link scheme)</span>}</div>;
  }
  if (block.kind === 'opaque') return <div key={index} className="toolCallRow__unsupported" role="note">{unsupportedNotice(block)}</div>;
  return <div key={index} className="toolCallRow__unsupported" role="note">This content block could not be rendered.</div>;
}

function unsupportedNotice(block: Extract<ToolResultBlock, { kind: 'opaque' }>): string {
  const raw = block.raw;
  if (typeof raw === 'object' && raw !== null && 'data' in raw && typeof raw.data === 'object' && raw.data !== null && 'source_type' in raw.data) {
    const sourceType = raw.data.source_type;
    if (typeof sourceType === 'string' && sourceType.length > 0 && sourceType.length <= 128) {
      return `The source block “${sourceType}” is unsupported here. It remains recoverable in the complete original result.`;
    }
  }
  const sourceType = block.observedType.length <= 128 ? block.observedType : 'unrecognized';
  return `The source block “${sourceType}” is unsupported here. It remains recoverable in the complete original result.`;
}

export function ToolResultContent({ blocks, toolName, rowStateKey = 'tool-result', conversationId }: { blocks: readonly ToolResultBlock[]; toolName: string; rowStateKey?: string; conversationId?: string }) {
  // One card per artifact: a block naming an artifact an earlier block already named is not drawn again.
  const repeated = useMemo(() => {
    const seen = new Set<string>();
    return blocks.map((block) => {
      const key = block.kind === 'json' || block.kind === 'text' ? artifactKey(artifactToolResult(toolName, block.text)) : '';
      if (key === '') return false;
      if (seen.has(key)) return true;
      seen.add(key); return false;
    });
  }, [blocks, toolName]);
  return <>
    {blocks.length > 0 && <div className="toolCallRow__blocks">{blocks.map((block, index) => <BlockView key={`${block.kind}-${index}`} block={block} index={index} rowStateKey={rowStateKey} conversationId={conversationId} toolName={toolName} shownArtifact={repeated[index]} />)}</div>}
  </>;
}

export function ToolResultAudit({ blocks, originalResult, structuredContent, auditOpen = false, rowStateKey = 'tool-audit' }: {
  blocks: readonly ToolResultBlock[]; originalResult?: ToolResultArtifactRef; structuredContent?: unknown; auditOpen?: boolean; rowStateKey?: string;
}) {
  const originalHref = safeObjectURI(originalResult?.uri);
  const originalDownloadHref = objectDownloadURI(originalResult?.uri, 'mcp-result.json');
  const preserved = blocks.flatMap((block, index) => {
    const metadata = block.kind === 'opaque' ? block.raw : block.rawData;
    return metadata === undefined ? [] : [{ index, kind: block.kind, metadata }];
  });
  return <>
    {preserved.length > 0 && <><div className="toolCallRow__auditLabel">Preserved block metadata and unsupported payload references</div><pre className="toolCallRow__metadata">{JSON.stringify(preserved, null, 2)}</pre></>}
    {originalDownloadHref && <a className="toolCallRow__download" href={originalDownloadHref}>Download complete original MCP result</a>}
    {originalResult && <div className="toolCallRow__identity">Original result: {originalResult.size} bytes · SHA-256 {originalResult.sha256}</div>}
    {originalResult && originalHref && <ExactOriginalPreview artifact={originalResult} href={originalHref} auditOpen={auditOpen} rowStateKey={rowStateKey} />}
    {originalResult && structuredContent !== undefined && <div className="toolCallRow__sourceText">Structured content is included in the preserved original result.</div>}
    {!originalResult && structuredContent !== undefined && <><div className="toolCallRow__auditLabel">Structured content</div><CopyJSON text={JSON.stringify(structuredContent, null, 2)} label="structured content" /></>}
  </>;
}

const inlineAuditLimit = 256 * 1024;
const idleOriginalPreview = { status: 'idle' as const };

function ExactOriginalPreview({ artifact, href, auditOpen, rowStateKey }: { artifact: ToolResultArtifactRef; href: string; auditOpen: boolean; rowStateKey: string }) {
  // The verified text is a cache of THIS artifact: keyed by its identity, so a replaced result never shows the old bytes.
  const identity = JSON.stringify([artifact.uri, artifact.sha256, artifact.size, artifact.media_type]);
  const [state, setState] = useTranscriptRowValue<{ status: 'idle' | 'loading' | 'ready' | 'error'; text?: string; message?: string; started?: boolean }>(rowStateKey, 'tool.originalPreview', idleOriginalPreview, identity);
  const [previewOpen, setPreviewOpen] = useTranscriptRowValue(rowStateKey, 'tool.originalPreviewOpen', false);
  const load = async () => {
    if (state.started) return;
    setState((old) => ({ ...old, started: true }));
    if (artifact.size > inlineAuditLimit) { setState({ status: 'error', message: 'Original result exceeds the 256 KiB inline preview limit. Download it or retrieve bounded chunks with mcp.read_result.' }); return; }
    if (!/^gormlin-objects:\/\/sha256\/[a-f0-9]{2}\/[a-f0-9]{2}\/[a-f0-9]{64}$/.test(artifact.uri)
      || artifact.media_type !== 'application/json' || !/^[a-f0-9]{64}$/.test(artifact.sha256)) {
      setState({ status: 'error', message: 'Original result reference is not an owned JSON object. The download remains available.' }); return;
    }
    setState({ status: 'loading' });
    try {
      const response = await fetch(href);
      if (!response.ok || response.body === null) throw new Error('response unavailable');
      const reader = response.body.getReader(); const chunks: Uint8Array[] = []; let length = 0;
      for (;;) {
        const part = await reader.read();
        if (part.done) break;
        length += part.value.byteLength;
        if (length > artifact.size || length > inlineAuditLimit) { await reader.cancel(); throw new Error('response too large'); }
        chunks.push(part.value);
      }
      if (length !== artifact.size) throw new Error('size mismatch');
      const bytes = new Uint8Array(length); let offset = 0;
      for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.byteLength; }
      if (typeof crypto === 'undefined' || !crypto.subtle) throw new Error('digest unavailable');
      const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
      const actualHash = Array.from(digest, (byte) => byte.toString(16).padStart(2, '0')).join('');
      if (actualHash !== artifact.sha256) throw new Error('digest mismatch');
      const text = new TextDecoder('utf-8', { fatal: true }).decode(bytes);
      setState({ status: 'ready', text });
    } catch {
      setState({ status: 'error', message: 'Could not verify the exact original result bytes. The download remains available.' });
    }
  };
  useEffect(() => { if (auditOpen && state.status === 'idle') void load(); }, [auditOpen, state.status, identity]);
  return <details className="toolCallRow__sourceJSON toolCallRow__exactOriginal" open={previewOpen}>
    <summary onClick={(event) => { event.preventDefault(); setPreviewOpen((value) => !value); }}>View exact original JSON</summary>
    {state.status === 'idle' && <span>Open this preview to verify the owned object before displaying or copying it.</span>}
    {state.status === 'loading' && <span role="status">Verifying original result bytes…</span>}
    {state.status === 'ready' && state.text !== undefined && <><div className="toolCallRow__auditLabel">Verified original JSON text</div><CopyJSON text={state.text} label="exact original MCP result JSON" /></>}
    {state.status === 'error' && <span role="status">{state.message}</span>}
  </details>;
}
