// Mirrors seam.PalaceMemoryMaxContentBytes, shared with Browser answer imports.
export const PALACE_MEMORY_MAX_CONTENT_BYTES = 8 * 1024 * 1024;
export interface PalaceDatabase { readonly name: string; readonly description: string; readonly created_at: string }
export interface PalaceDatabaseCreate { readonly command_id: string; readonly name: string; readonly description: string }
export interface PalaceDatabaseCreateReceipt { readonly command_id: string; readonly database: PalaceDatabase; readonly saved_at: string; readonly replayed: boolean }
export interface PalaceWrittenBy { readonly label: string; readonly kind?: string; readonly principal?: string; readonly operation_id?: string; readonly usage_attempt_id?: string; readonly model?: string; readonly route?: string }
export interface PalaceMemory { readonly id: number; readonly created_at: string; readonly updated_at: string; readonly memory_type: string; readonly subject: string; readonly content: string; readonly keywords?: readonly string[]; readonly tags?: readonly string[]; readonly foundational: boolean; readonly archived: boolean; readonly written_by?: PalaceWrittenBy }
export interface PalaceDatabasesReply { readonly databases: readonly PalaceDatabase[]; readonly default_database: string }
export interface PalaceRecentReply { readonly database: string; readonly memories: readonly PalaceMemory[] }
export interface PalaceSetReply extends PalaceMemory {}
export interface PalaceInstructionRef { readonly database: string; readonly memory_id: number; readonly digest: string }
export interface PalaceInstructionSnapshot { readonly reference: PalaceInstructionRef; readonly source_updated_at: string; readonly subject: string; readonly content: string }
export type PalaceMemoryArchive = 'active' | 'archived' | 'all';
export interface PalaceMemorySummary { readonly id: number; readonly subject: string; readonly memory_type: string; readonly updated_at: string; readonly archived: boolean; readonly foundational: boolean; readonly written_by?: PalaceWrittenBy }
export interface PalaceMemoryPage { readonly database: string; readonly memories: readonly PalaceMemorySummary[]; readonly total: number; readonly offset: number; readonly limit: number }
export interface PalaceMemoryMutation { readonly command_id: string; readonly database: string; readonly action: 'save' | 'delete'; readonly expected_updated_at: string; readonly memory: PalaceMemory }
export interface PalaceMemoryReceipt { readonly command_id: string; readonly database: string; readonly action: 'save' | 'delete'; readonly memory: PalaceMemory; readonly written_by?: PalaceWrittenBy; readonly saved_at: string; readonly replayed: boolean }
