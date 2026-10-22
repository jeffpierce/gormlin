import type { PalaceMemorySummary } from './palaceWire';
import { Schema } from './schemaNames';

export const PALACE_SEMANTIC_EMBED = Schema.PalaceSemanticEmbed;
export const PALACE_SEMANTIC_SEARCH = Schema.PalaceSemanticSearch;
export const PALACE_SEMANTIC_DEADLINE_MS = 610_000;
export type PalaceSemanticArchive = 'active' | 'archived' | 'all';

export interface PalaceEmbeddingProfile {
  readonly config_revision: number; readonly model: string; readonly model_digest: string;
  readonly input_scheme: string; readonly dimensions: number;
}
export interface PalaceSemanticEmbedCommand { readonly command_id: string; readonly database: string; readonly memory_id: number; readonly expected_updated_at: string }
export interface PalaceSemanticEmbedReceipt {
  readonly command_id: string; readonly database: string; readonly memory_id: number; readonly source_updated_at: string;
  readonly input_sha256: string; readonly input_bytes: number; readonly profile: PalaceEmbeddingProfile; readonly saved_at: string; readonly replayed: boolean;
}
export interface PalaceSemanticHit { readonly memory: PalaceMemorySummary; readonly score: number }
export interface PalaceSemanticPage {
  readonly database: string; readonly hits: readonly PalaceSemanticHit[]; readonly eligible: number; readonly indexed: number;
  readonly missing: number; readonly incompatible: number; readonly profile: PalaceEmbeddingProfile; readonly observed_at: string;
}
