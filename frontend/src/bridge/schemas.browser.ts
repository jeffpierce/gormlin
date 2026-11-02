export interface BrowserObservationPayload {
  readonly revision: number; readonly document_revision: number; readonly native_browser_id: number;
  readonly native_frame_id?: string; readonly native_request_id?: string; readonly native_event?: string;
  readonly request_status: number; readonly http_status?: number; readonly url?: string; readonly title?: string;
  readonly loading: boolean; readonly observed_at: string;
}

export interface BrowserTabPayload {
  readonly id: string; readonly url: string; readonly title: string;
  readonly loading: boolean; readonly pinned: boolean;
  /** The page's icon address, http or https only; absent when the page has none. */
  readonly favicon_url?: string;
}

export interface BrowserHistoryEntryPayload {
  readonly id: string; readonly url: string; readonly title: string; readonly observed_at: string;
}

export type BrowserHistoryReadError = '' | 'history_read_failed';
export type BrowserHistoryWriteError = '' | 'history_write_failed';
export interface BrowserHistoryStatusPayload {
  readonly revision: number; readonly loading: boolean;
  readonly read_error: BrowserHistoryReadError; readonly write_error: BrowserHistoryWriteError; readonly truncated?: boolean;
  readonly last_loaded_at: string | null; readonly receipt_id: string;
}

export interface BrowserBookmarkPayload {
  readonly id: string; readonly url: string; readonly title: string; readonly created_at: string;
}

export interface BrowserAnswerReferencePayload {
  readonly id: string; readonly tab_id: string; readonly conversation_id: string; readonly request_id: string;
  readonly operation_id: string; readonly observed_url: string; readonly state: string; readonly created_at: string; readonly updated_at: string;
}

export interface BrowserActor {
  readonly operation_id: string; readonly conversation_id: string; readonly standing_agent_id: string;
  readonly host_id: string; readonly endpoint_id: string;
  readonly attachment_id: string; readonly attachment_revision: number;
  readonly accepted_at: string;
}

export type BrowserInputOwnerState = 'human' | 'agent' | 'transition' | 'unavailable';

export interface BrowserInputOwnerPayload {
  readonly revision: number; readonly state: BrowserInputOwnerState; readonly auto_acquire: boolean;
  readonly owner: BrowserActor | null; readonly previous_owner: BrowserActor | null;
  readonly resumable: boolean; readonly expires_at: string | null; readonly cause: string;
  readonly receipt_id: string; readonly changed_at?: string; readonly effect_unobserved: boolean;
}

export type BrowserNavigationOutcome = 'issued' | 'effect_interrupted' | 'rejected';

export interface BrowserNavigationReceiptPayload {
  readonly operation_id: string; readonly action: string; readonly outcome: BrowserNavigationOutcome;
  readonly error_code?: string; readonly effect_started: boolean; readonly completion: 'not_confirmed';
  readonly association: 'not_correlated'; readonly observed_state: BrowserObservationPayload;
}

/**
 * Observed page reads by one accepted operation against the named target. The
 * host only ever counts reads that returned; sources_total is present only when
 * the producer observed a declared source set, so a consumer must not infer a
 * total, a percentage, or a remaining count from sources_read alone.
 */
export interface BrowserSourceProgressPayload {
  readonly operation_id: string; readonly standing_agent_id?: string;
  readonly target_id: string; readonly generation: number;
  readonly sources_read: number; readonly sources_total?: number;
  readonly latest_host?: string; readonly observed_at: string;
}

export interface BrowserStatePayload {
  readonly attached: boolean; readonly target_id?: string; readonly generation?: number;
  readonly url?: string; readonly title?: string; readonly reason?: string;
  readonly loading?: boolean; readonly can_go_back?: boolean; readonly can_go_forward?: boolean;
  readonly error?: string; readonly observation?: BrowserObservationPayload | null;
  readonly navigation?: BrowserNavigationReceiptPayload | null;
  readonly input_owner: BrowserInputOwnerPayload;
  readonly tabs?: readonly BrowserTabPayload[];
  readonly active_tab_id?: string;
  readonly history?: readonly BrowserHistoryEntryPayload[];
  readonly history_status?: BrowserHistoryStatusPayload | null;
  readonly bookmarks?: readonly BrowserBookmarkPayload[];
  readonly answers?: readonly BrowserAnswerReferencePayload[];
  readonly keyboard_shortcut?: BrowserKeyboardShortcutPayload | null;
  readonly source_progress?: BrowserSourceProgressPayload | null;
}

export interface BrowserKeyboardShortcutPayload {
  readonly receipt_id: string; readonly key: string; readonly action: string;
  readonly target_id: string; readonly generation: number; readonly outcome: string;
  readonly error_code?: string;
}
