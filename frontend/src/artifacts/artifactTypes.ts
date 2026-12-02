export const ARTIFACT_FAMILIES = ['image', 'svg', 'html', 'mermaid', 'markdown', 'code', 'text', 'spreadsheet', 'pdf', 'document', 'presentation', 'audio', 'video', 'archive', 'file'] as const;
export type ArtifactFamily = typeof ARTIFACT_FAMILIES[number];

export interface ArtifactReceipt {
  id: string; version: number; title: string; family: ArtifactFamily; media_type: string;
  filename: string; language: string; digest: string; size: number; uri: string;
  conversation: string; author_agent: string; operation_id: string; created_at: string;
}
export interface ArtifactQuery { conversation?: string; family?: ArtifactFamily; search?: string; }
export interface ArtifactTextPreview { kind: 'text'; text: string; truncated: boolean; language: string; }
/** `source` carries markup already in hand (a legacy result that held its own content); the page then does not fetch `uri`. */
export interface ArtifactObjectPreview { kind: 'object'; uri: string; source?: string; }
export interface ArtifactPdfPreview { kind: 'pdf'; page_count: number; first_page: number; pages: readonly string[]; }
export interface ArtifactSheet { name: string; total_rows: number; total_cols: number; }
export interface ArtifactSpreadsheetPreview {
  kind: 'spreadsheet'; sheets: readonly ArtifactSheet[]; sheet: string; row_offset: number;
  rows: readonly (readonly string[])[]; col_count: number; columns: readonly string[]; truncated: boolean;
}
export interface ArtifactDocumentPreview { kind: 'document'; html: string; images: readonly string[]; fidelity: 'faithful' | 'approximate'; notes: readonly string[]; }
export interface ArtifactPresentationPreview { kind: 'presentation'; width: number; height: number; slides: readonly string[]; fidelity: 'faithful' | 'approximate'; notes: readonly string[]; }
export interface ArtifactArchivePreview { kind: 'archive'; entries: readonly { name: string; size: number }[]; total_entries: number; truncated: boolean; }
export interface ArtifactFilePreview { kind: 'file'; }
export type ArtifactPreview = ArtifactTextPreview | ArtifactObjectPreview | ArtifactPdfPreview | ArtifactSpreadsheetPreview | ArtifactDocumentPreview | ArtifactPresentationPreview | ArtifactArchivePreview | ArtifactFilePreview;

/** `mode` defaults to `full`: inline cards ask for `inline`, the viewer for `full`. `page` is the 1-based first PDF page. */
export interface ArtifactPreviewOptions { sheet?: string; row_offset?: number; mode?: 'inline' | 'full'; page?: number; }

export interface ArtifactClient {
  list(query: ArtifactQuery): Promise<readonly ArtifactReceipt[]>;
  read(id: string, version?: number): Promise<ArtifactReceipt>;
  preview(receipt: ArtifactReceipt, options?: ArtifactPreviewOptions): Promise<ArtifactPreview>;
  openExternal(receipt: ArtifactReceipt): Promise<void>;
  reveal(receipt: ArtifactReceipt): Promise<void>;
  /** The owned-object download URL (the LAN view's /lan/objects URL there); null when the receipt names no stored object. */
  downloadHref(receipt: ArtifactReceipt): string | null;
}
export function isArtifactFamily(value: unknown): value is ArtifactFamily {
  return typeof value === 'string' && (ARTIFACT_FAMILIES as readonly string[]).includes(value);
}
function record(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null && !Array.isArray(value); }
export function parseArtifactReceipt(value: unknown): ArtifactReceipt | null {
  let parsed = value;
  if (typeof parsed === 'string') { try { parsed = JSON.parse(parsed); } catch { return null; } }
  if (!record(parsed)) return null;
  // `language` is omitted by the host when empty.
  const keys = ['id', 'title', 'family', 'media_type', 'filename', 'digest', 'uri', 'conversation', 'author_agent', 'operation_id', 'created_at'];
  const row: Record<string, unknown> = parsed.language === undefined ? { ...parsed, language: '' } : parsed;
  if (keys.some((key) => typeof row[key] !== 'string') || typeof row.language !== 'string' || !isArtifactFamily(row.family)
    || !Number.isSafeInteger(row.version) || (row.version as number) < 1
    || !Number.isSafeInteger(row.size) || (row.size as number) < 0
    || !/^[a-f0-9]{64}$/.test(row.digest as string)
    || row.uri !== `gormlin-objects://sha256/${(row.digest as string).slice(0, 2)}/${(row.digest as string).slice(2, 4)}/${row.digest as string}`) return null;
  return row as unknown as ArtifactReceipt;
}
export function spreadsheetPage(offset: number, requestedRows: number, totalRows: number): { offset: number; limit: number; end: number } {
  const safeOffset = Math.max(0, Math.min(Math.floor(offset), Math.max(0, totalRows)));
  const limit = Math.max(1, Math.floor(requestedRows));
  return { offset: safeOffset, limit, end: Math.min(totalRows, safeOffset + limit) };
}
/**
 * How a chat card presents a family: `preview` draws it in place (an archive's entry list included), `snippet` shows the head of its text, `card` is a
 * title card with its actions. Text and code families (and documents) are the ones that open in the Board slot.
 */
export type ArtifactPresentation = 'preview' | 'snippet' | 'card';
export function artifactPresentation(family: ArtifactFamily): ArtifactPresentation {
  if (['image', 'svg', 'html', 'mermaid', 'pdf', 'spreadsheet', 'presentation', 'audio', 'video', 'archive'].includes(family)) return 'preview';
  if (['markdown', 'code', 'text'].includes(family)) return 'snippet';
  // An archive lists its first entries in the card (the host answers an inline preview with at most 20); a document or other file is a title card.
  return 'card';
}
/** The families that open by themselves when created in the live turn: the ones chat cannot draw. */
export function opensAutomatically(family: ArtifactFamily): boolean {
  return ['markdown', 'code', 'text', 'document'].includes(family);
}
export function artifactPreviewKind(family: ArtifactFamily): ArtifactPreview['kind'] {
  if (['image', 'svg', 'html', 'mermaid', 'audio', 'video'].includes(family)) return 'object';
  if (family === 'pdf') return 'pdf';
  if (family === 'spreadsheet') return 'spreadsheet';
  if (family === 'document') return 'document';
  if (family === 'presentation') return 'presentation';
  if (family === 'archive') return 'archive';
  if (family === 'file') return 'file';
  return 'text';
}
