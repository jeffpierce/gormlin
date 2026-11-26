import type { BrowserControlAction } from './browserClient';

export type { BrowserControlAction };

export interface BrowserControlOptions {
  readonly request_revision?: number;
  readonly session_save_revision?: number;
  readonly secure_session_generation?: string;
  readonly tab_id?: string;
  readonly pinned?: boolean;
  readonly agent_readable?: boolean;
  readonly block_popups_in_private_tabs?: boolean;
  readonly to_index?: number;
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
  readonly text?: string;
}

export type BrowserAnswerPalaceState = 'unsaved' | 'saved' | 'failed' | 'unavailable';
export interface BrowserAnswerPalaceSource {
  readonly principal_id: string; readonly conversation_id: string; readonly operation_id: string; readonly message_id: string;
}
export interface BrowserAnswerPalacePayload {
  readonly answer_id: string; readonly source: BrowserAnswerPalaceSource;
  readonly database: string; readonly state: BrowserAnswerPalaceState; readonly memory_id?: number;
  readonly error_code?: string; readonly error?: string;
}
