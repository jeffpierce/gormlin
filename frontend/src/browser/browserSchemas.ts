import type { BrowserActor, BrowserAnswerReferencePayload, BrowserBookmarkPayload, BrowserHistoryEntryPayload, BrowserHistoryStatusPayload, BrowserInputOwnerPayload, BrowserNavigationReceiptPayload, BrowserObservationPayload, BrowserTabPayload } from '../bridge/schemas';
import type { BrowserAnswerPrimeState } from './browserAnswerPrimeWire';

export type BrowserControlAction = 'navigate' | 'back' | 'forward' | 'reload' | 'stop' | 'home' | 'state' | 'new_tab' | 'close_tab' | 'switch_tab' | 'reopen_closed_tab' | 'set_tab_pinned' | 'move_tab' | 'toggle_bookmark' | 'record_answer_ref' | 'close_answer_ref' | 'save_answer_palace' | 'answer_palace_state' | 'prepare_answer_prime' | 'answer_prime_state' | 'retry_history' | 'take_wheel' | 'resume_agent' | 'allow_agent' | 'stop_agent' | 'reload_hard' | 'close_other_tabs' | 'find' | 'stop_find' | 'download_open' | 'download_show' | 'download_cancel' | 'download_clear' | 'download_pause' | 'download_resume' | 'page_zoom_in' | 'page_zoom_out' | 'page_zoom_reset' | 'bookmark_remove' | 'history_remove' | 'history_clear' | 'page_permission_allow_once' | 'page_permission_always' | 'page_permission_block' | 'page_permission_dismiss' | 'page_permission_forget';

export type BrowserActorPayload = BrowserActor;
export type BrowserInputOwner = BrowserInputOwnerPayload;

export interface BrowserControlOptions {
  readonly expected_owner_operation_id?: string;
  readonly tab_id?: string;
  readonly pinned?: boolean;
  readonly to_index?: number;
  readonly active_tab_id?: string;
  readonly answer_id?: string;
  readonly conversation_id?: string;
  readonly request_id?: string;
  readonly operation_id?: string;
  readonly observed_url?: string;
  readonly answer_state?: string;
  readonly download_id?: number;
  readonly query?: string;
  readonly forward?: boolean;
  readonly find_next?: boolean;
  readonly origin?: string;
  readonly permission?: string;
}

export interface BrowserControlPayload {
  readonly action: BrowserControlAction;
  readonly url?: string;
  readonly target_id: string;
  readonly generation: number;
  readonly expected_document_revision?: number;
  readonly expected_owner_revision: number;
  readonly expected_owner_operation_id: string;
  readonly tab_id?: string;
  readonly pinned?: boolean;
  readonly to_index?: number;
  readonly active_tab_id?: string;
  readonly answer_id?: string;
  readonly conversation_id?: string;
  readonly request_id?: string;
  readonly operation_id?: string;
  readonly observed_url?: string;
  readonly answer_state?: string;
  readonly download_id?: number;
  readonly query?: string;
  readonly forward?: boolean;
  readonly find_next?: boolean;
  readonly origin?: string;
  readonly permission?: string;
}

export type BrowserAnswerPalaceState = 'unsaved' | 'pending' | 'saved' | 'failed' | 'unavailable';
export interface BrowserAnswerPalaceSource {
  readonly principal_id: string; readonly conversation_id: string; readonly operation_id: string; readonly message_id: string;
}
export interface BrowserAnswerPalaceReceipt {
  readonly source_key: string; readonly payload_digest: string; readonly database: string; readonly memory_id: number;
  readonly receipt_id: string; readonly saved_at: string; readonly verified_at: string;
}
export interface BrowserAnswerPalacePayload {
  readonly answer_id: string; readonly source: BrowserAnswerPalaceSource; readonly source_key: string; readonly payload_digest: string;
  readonly database: string; readonly state: BrowserAnswerPalaceState; readonly receipt?: BrowserAnswerPalaceReceipt;
  readonly error_code?: string; readonly error?: string;
}

export interface BrowserControlReplyPayload {
  readonly action: BrowserControlAction;
  readonly outcome: 'issued' | 'accepted' | 'effect_interrupted' | 'rejected' | 'observed';
  readonly error_code?: string;
  readonly attached: boolean;
  readonly target_id: string;
  readonly generation: number;
  readonly url?: string;
  readonly title?: string;
  readonly loading: boolean;
  readonly can_go_back: boolean;
  readonly can_go_forward: boolean;
  readonly error?: string;
  readonly observation?: BrowserObservationPayload | null;
  readonly navigation?: BrowserNavigationReceiptPayload | null;
  readonly input_owner: BrowserInputOwnerPayload;
  readonly tabs?: readonly BrowserTabPayload[];
  readonly active_tab_id?: string;
  readonly history?: readonly BrowserHistoryEntryPayload[];
  readonly bookmarks?: readonly BrowserBookmarkPayload[];
  readonly answers?: readonly BrowserAnswerReferencePayload[];
  readonly history_status?: BrowserHistoryStatusPayload | null;
  readonly answer_palace?: BrowserAnswerPalacePayload | null;
  readonly answer_prime?: BrowserAnswerPrimeState | null;
}
