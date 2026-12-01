import { parseArtifactReceipt } from '../artifacts/artifactTypes';
import type { ArtifactReceipt } from '../artifacts/artifactTypes';
import { reportRenderFailure } from '../artifacts/artifactFailureGate';

/**
 * What the artifact tool's result says about one artifact.
 * - receipt: a gormlin.artifact.receipt.v1 (the shape every create/update/get returns now).
 * - legacy: the older result that carried the document's own content. It has no `id`, so `receipt.id` is a stand-in
 *   (`legacy-<digest>`) until the host's record is found by digest; the content in hand draws it if the host cannot.
 * - ref: a result that history shortened (a text block cut at 4 KiB). Only its head survived: the identity, or for an
 *   older result the digest, version and conversation. `fallback` is a receipt built from that head when it was enough.
 */
export type ArtifactToolResult =
  | { readonly kind: 'receipt'; readonly receipt: ArtifactReceipt }
  | { readonly kind: 'legacy'; readonly receipt: ArtifactReceipt; readonly content: string }
  | { readonly kind: 'ref'; readonly id: string; readonly version: number; readonly digest: string; readonly conversation: string; readonly fallback: ArtifactReceipt | null };

const LEGACY_KINDS: Readonly<Record<string, { media: string; ext: string }>> = {
  html: { media: 'text/html', ext: 'html' }, svg: { media: 'image/svg+xml', ext: 'svg' },
  markdown: { media: 'text/markdown', ext: 'md' }, mermaid: { media: 'text/vnd.mermaid', ext: 'mmd' },
};
const HOST_ID = /^[a-z0-9]{32}$/;
const DIGEST = /^[a-f0-9]{64}$/;

/** True for an id the host issued; a legacy result's stand-in id is not one, so the host is never asked about it. */
export function isHostArtifactId(id: string): boolean { return HOST_ID.test(id); }

function isRecord(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null && !Array.isArray(value); }

const reported = new Set<string>();
/** A result the page could not turn into a card is said once in the log, with what was seen; never silently. */
function reportUnreadable(text: string, cause: string): void {
  const key = `${cause}:${text.length}:${text.slice(0, 96)}`;
  if (reported.has(key)) return;
  if (reported.size > 200) reported.clear();
  reported.add(key);
  reportRenderFailure(cause, 'chat', { family: 'unknown', size: text.length, digest: 'unavailable' });
}

function legacyReceipt(item: Record<string, unknown>, size: number): ArtifactReceipt | null {
  const spec = typeof item.kind === 'string' ? LEGACY_KINDS[item.kind] : undefined;
  if (!spec || typeof item.title !== 'string' || typeof item.digest !== 'string' || !DIGEST.test(item.digest)) return null;
  const text = (key: string): string => typeof item[key] === 'string' ? item[key] as string : '';
  const id = typeof item.id === 'string' && HOST_ID.test(item.id) ? item.id : `legacy-${item.digest.slice(0, 24)}`;
  return parseArtifactReceipt({
    id, version: item.version, title: item.title, family: item.kind, media_type: spec.media,
    filename: `${item.title.replace(/[^A-Za-z0-9 ._-]/g, '_').slice(0, 80) || 'artifact'}.${spec.ext}`, language: '',
    digest: item.digest, size, uri: `gormlin-objects://sha256/${item.digest.slice(0, 2)}/${item.digest.slice(2, 4)}/${item.digest}`,
    conversation: text('conversation'), author_agent: text('author_agent'), operation_id: text('operation_id'), created_at: text('created_at'),
  });
}

/** An older result carried the document itself, with no id; its size must match its content, as it always had to. */
function legacyDocument(item: Record<string, unknown>): ArtifactToolResult | null {
  if (typeof item.content !== 'string' || typeof item.size !== 'number' || item.size !== new TextEncoder().encode(item.content).length) return null;
  const receipt = legacyReceipt(item, item.size);
  return receipt ? { kind: 'legacy', receipt, content: item.content } : null;
}

function headString(head: string, key: string): string | undefined {
  return new RegExp(`"${key}"\\s*:\\s*"((?:[^"\\\\]|\\\\.)*)"`).exec(head)?.[1];
}
function jsonString(raw: string | undefined): string {
  if (raw === undefined) return '';
  try { return JSON.parse(`"${raw}"`) as string; } catch { return ''; }
}

/**
 * History cuts a result to a 4 KiB head, so a long one is not JSON any more. A receipt writes its identity first, so it
 * survives the cut; an older result has no id but writes its digest, version and conversation before its content. A cut
 * list result names no single artifact and is left alone, and so is text that is not a JSON object at all (the
 * "[Output shortened]" note, an error sentence).
 */
function recoverCut(text: string): ArtifactToolResult | null {
  const head = text.slice(0, 4096);
  if (!/^\s*\{/.test(head) || /^\s*\{\s*"artifacts"/.test(head)) return null;
  const id = headString(head, 'id');
  const digest = headString(head, 'digest');
  const version = /"version"\s*:\s*(\d{1,6})\b/.exec(head)?.[1];
  const hostId = id !== undefined && HOST_ID.test(id) ? id : '';
  const conversation = jsonString(headString(head, 'conversation'));
  if (!version || Number(version) < 1 || (hostId === '' && (digest === undefined || !DIGEST.test(digest)))) { reportUnreadable(text, 'card_parse_failed'); return null; }
  const size = /"size"\s*:\s*(\d{1,12})\b/.exec(head)?.[1];
  const fallback = digest !== undefined && size !== undefined
    ? legacyReceipt({ version: Number(version), title: jsonString(headString(head, 'title')) || 'Artifact', kind: headString(head, 'kind'), digest,
      conversation, author_agent: jsonString(headString(head, 'author_agent')), operation_id: headString(head, 'operation_id') ?? '' }, Number(size)) : null;
  return { kind: 'ref', id: hostId, version: Number(version), digest: digest ?? '', conversation, fallback };
}

export function artifactToolResult(toolName: string, value: unknown): ArtifactToolResult | null {
  if (toolName !== 'artifact' || typeof value !== 'string') return null;
  if (!/^\s*\{/.test(value)) return null; // an error sentence or the "[Output shortened]" note: not a result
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
