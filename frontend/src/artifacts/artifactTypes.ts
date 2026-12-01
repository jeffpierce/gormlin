export const ARTIFACT_FAMILIES = ['image', 'svg', 'html', 'mermaid', 'markdown', 'code', 'text', 'spreadsheet', 'pdf', 'document', 'presentation', 'audio', 'video', 'archive', 'file'] as const;
export type ArtifactFamily = typeof ARTIFACT_FAMILIES[number];

export interface ArtifactReceipt {
  id: string; version: number; title: string; family: ArtifactFamily; media_type: string;
  filename: string; language: string; digest: string; size: number; uri: string;
  conversation: string; author_agent: string; operation_id: string; created_at: string;
}
export interface ArtifactQuery { conversation?: string; family?: ArtifactFamily; search?: string; }
export interface ArtifactTextPreview { kind: 'text'; text: string; truncated: boolean; language: string; }
export interface ArtifactObjectPreview { kind: 'object'; uri: string; }
export interface ArtifactPdfPreview { kind: 'pdf'; page_count: number; pages: readonly string[]; }
export interface ArtifactSheet { name: string; total_rows: number; total_cols: number; }
export interface ArtifactSpreadsheetPreview {
  kind: 'spreadsheet'; sheets: readonly ArtifactSheet[]; sheet: string; row_offset: number;
  rows: readonly (readonly string[])[]; col_count: number; truncated: boolean;
}
export interface ArtifactDocumentPreview { kind: 'document'; html: string; images: readonly string[]; fidelity: 'faithful' | 'approximate'; notes: readonly string[]; }
export interface ArtifactPresentationPreview { kind: 'presentation'; width: number; height: number; slides: readonly string[]; fidelity: 'faithful' | 'approximate'; notes: readonly string[]; }
export interface ArtifactArchivePreview { kind: 'archive'; entries: readonly { name: string; size: number }[]; }
export interface ArtifactFilePreview { kind: 'file'; }
export type ArtifactPreview = ArtifactTextPreview | ArtifactObjectPreview | ArtifactPdfPreview | ArtifactSpreadsheetPreview | ArtifactDocumentPreview | ArtifactPresentationPreview | ArtifactArchivePreview | ArtifactFilePreview;

export interface ArtifactClient {
  list(query: ArtifactQuery): Promise<readonly ArtifactReceipt[]>;
  read(id: string, version?: number): Promise<ArtifactReceipt>;
  preview(receipt: ArtifactReceipt, options?: { sheet?: string; row_offset?: number }): Promise<ArtifactPreview>;
  openExternal(receipt: ArtifactReceipt): Promise<void>;
  reveal(receipt: ArtifactReceipt): Promise<void>;
  downloadHref(receipt: ArtifactReceipt): string;
}
export function isArtifactFamily(value: unknown): value is ArtifactFamily {
  return typeof value === 'string' && (ARTIFACT_FAMILIES as readonly string[]).includes(value);
}
function record(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null && !Array.isArray(value); }
export function parseArtifactReceipt(value: unknown): ArtifactReceipt | null {
  let row = value;
  if (typeof row === 'string') { try { row = JSON.parse(row); } catch { return null; } }
  if (!record(row)) return null;
  const keys = ['id', 'title', 'family', 'media_type', 'filename', 'language', 'digest', 'uri', 'conversation', 'author_agent', 'operation_id', 'created_at'];
  if (keys.some((key) => typeof row[key] !== 'string') || !isArtifactFamily(row.family)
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
