import { parseArtifactReceipt } from '../artifacts/artifactTypes';
import type { ArtifactReceipt } from '../artifacts/artifactTypes';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/**
 * What the artifact tool's result says about one artifact.
 * - receipt: a gormlin.artifact.receipt.v1 (the shape every create/update/get returns now).
 * - legacy: the older result that carried the document's own content; it still draws from that content when the host cannot.
 * - ref: a result that history shortened. Only the identity survived, so the host is asked for the receipt.
 */
export type ArtifactToolResult =
  | { readonly kind: 'receipt'; readonly receipt: ArtifactReceipt }
  | { readonly kind: 'legacy'; readonly receipt: ArtifactReceipt; readonly content: string }
  | { readonly kind: 'ref'; readonly id: string; readonly version: number };

const LEGACY_KINDS: Readonly<Record<string, { media: string; ext: string }>> = {
  html: { media: 'text/html', ext: 'html' }, svg: { media: 'image/svg+xml', ext: 'svg' },
  markdown: { media: 'text/markdown', ext: 'md' }, mermaid: { media: 'text/vnd.mermaid', ext: 'mmd' },
};

function isRecord(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null && !Array.isArray(value); }

const reported = new Set<string>();
/** A result the page could not turn into a card is said once in the log, with what was seen; never silently. */
function reportUnreadable(text: string, cause: string): void {
  const key = `${cause}:${text.length}:${text.slice(0, 96)}`;
  if (reported.has(key)) return;
  if (reported.size > 200) reported.clear();
  reported.add(key);
  reportActiveUIEvent({ level: 'warn', event: 'artifact.render_failed', surface: 'chat', cause,
    fields: { family: 'unknown', size: text.length, digest: 'unavailable' } });
}

/** An older result carried the document itself; its size must match its content, as it always had to. */
function legacyDocument(item: Record<string, unknown>): ArtifactToolResult | null {
  const spec = typeof item.kind === 'string' ? LEGACY_KINDS[item.kind] : undefined;
  if (!spec || typeof item.id !== 'string' || !/^[a-z0-9]{32}$/.test(item.id) || typeof item.title !== 'string'
    || typeof item.content !== 'string' || typeof item.size !== 'number' || item.size !== new TextEncoder().encode(item.content).length) return null;
  const text = (key: string): string => typeof item[key] === 'string' ? item[key] as string : '';
  const receipt = parseArtifactReceipt({
    id: item.id, version: item.version, title: item.title, family: item.kind, media_type: spec.media,
    filename: `${item.title.replace(/[^A-Za-z0-9 ._-]/g, '_').slice(0, 80) || 'artifact'}.${spec.ext}`, language: '',
    digest: item.digest, size: item.size, uri: typeof item.digest === 'string' ? `gormlin-objects://sha256/${item.digest.slice(0, 2)}/${item.digest.slice(2, 4)}/${item.digest}` : '',
    conversation: text('conversation'), author_agent: text('author_agent'), operation_id: text('operation_id'), created_at: text('created_at'),
  });
  return receipt ? { kind: 'legacy', receipt, content: item.content } : null;
}

/**
 * History cuts a result to a short preview, so a long one is not JSON any more. The receipt's identity is written
 * first, so it survives the cut; a cut list result names no single artifact and is left alone.
 */
function recoverCut(text: string): ArtifactToolResult | null {
  const head = text.slice(0, 4096); // history keeps a 4 KiB head
  if (/^\s*\{\s*"artifacts"/.test(head)) return null;
  const id = /"id"\s*:\s*"([a-z0-9]{32})"/.exec(head)?.[1];
  const version = /"version"\s*:\s*(\d{1,6})\b/.exec(head)?.[1];
  if (!id || !version || Number(version) < 1) { reportUnreadable(text, 'card_parse_failed'); return null; }
  return { kind: 'ref', id, version: Number(version) };
}

export function artifactToolResult(toolName: string, value: unknown): ArtifactToolResult | null {
  if (toolName !== 'artifact' || typeof value !== 'string') return null;
  let row: unknown;
  try { row = JSON.parse(value); } catch { return recoverCut(value); }
  if (!isRecord(row) || Array.isArray(row.artifacts)) return null; // a list names no single artifact
  // get with include_content wraps the receipt next to the text.
  const receipt = parseArtifactReceipt(isRecord(row.receipt) ? row.receipt : row);
  if (receipt) return { kind: 'receipt', receipt };
  const legacy = legacyDocument(row);
  if (legacy) return legacy;
  reportUnreadable(value, 'card_parse_failed');
  return null;
}

export function artifactPreviewDocument(content: string, kind: 'html' | 'svg'): string {
  const csp = "default-src 'none'; script-src 'unsafe-inline' data:; style-src 'unsafe-inline' data:; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'; navigate-to 'none'";
  const report = `<script>addEventListener('error',e=>parent.postMessage({type:'gormlin-artifact-error',message:String(e.message||'Page script failed')},'*'));addEventListener('unhandledrejection',e=>parent.postMessage({type:'gormlin-artifact-error',message:String(e.reason||'Page script failed')},'*'))<\/script>`;
  const source = kind === 'svg' && !/<html\b/i.test(content) && !/<svg\b/i.test(content) ? `<svg xmlns="http://www.w3.org/2000/svg">${content}</svg>` : content;
  const meta = `<meta http-equiv="Content-Security-Policy" content="${csp}">`;
  // A bare SVG scales to the frame instead of overflowing it.
  const fit = kind === 'svg' ? '<style>body{margin:0}body>svg{max-width:100%;height:auto}</style>' : '';
  // Never search or splice authored source for a head tag: text that looks
  // like markup can appear in comments, titles, scripts, or other raw text.
  // Multiple CSP policies are enforced together, so an authored policy can
  // restrict this preview but cannot loosen the policy installed here.
  return `<!doctype html><html><head>${meta}${fit}${report}</head><body>${source}</body></html>`;
}
