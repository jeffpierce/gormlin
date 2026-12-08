import type {
  BrowserAnswerReference, BrowserBookmark, BrowserControlResult, BrowserDownload, BrowserFind, BrowserHistoryEntry,
  BrowserHistoryStatus, BrowserKeyboardShortcut, BrowserNavigationReceipt, BrowserObservation, BrowserOwnership as GeneratedBrowserOwnership,
  BrowserJSDialog, BrowserPagePermission, BrowserPopup, BrowserSecureStatus, BrowserSourceProgress, BrowserStateEvent, BrowserTab, PagePermissionRule,
  BrowserSessionSaveStatus, BrowserCloseStatus,
} from '../bridge/generated/browser.gen';

export { SchemaBrowserControl, SchemaBrowserState } from '../bridge/generated/browser.gen';
export type {
  BrowserActor, BrowserAnswerReference, BrowserBookmark, BrowserControlAction, BrowserControlEvent, BrowserControlOutcome,
  BrowserControlResult, BrowserDownload, BrowserFind, BrowserHistoryEntry, BrowserHistoryStatus, BrowserKeyboardShortcut,
  BrowserNavigationReceipt, BrowserObservation, BrowserOwnerState, BrowserJSDialog, BrowserPagePermission, BrowserPopup,
  BrowserSecureNotice, BrowserSecureStatus, BrowserSourceProgress, BrowserStateEvent, BrowserTab, PagePermissionRule,
} from '../bridge/generated/browser.gen';

export type BrowserLatchDurability = 'unknown' | 'saved' | 'pending' | 'failed';
// The generated wire type is updated by the central browser wiregen gate. Keep
// this consumer compatible with both that generated form and legacy snapshots.
export type BrowserOwnership = GeneratedBrowserOwnership & {
  readonly latch_durability?: BrowserLatchDurability;
  readonly latch_durability_revision?: number;
};

/**
 * What the Browser surfaces render. It is the host's gormlin.browser.state.v1
 * event (typed by the generated wire layer, go run ./tools/wiregen) with the
 * ids nullable until a target has been attached, plus one page-local field.
 * Both the event and the control reply come from Gormlin's own host, so
 * neither is re-validated here.
 */
export interface BrowserViewState {
  readonly session_save?: BrowserSessionSaveStatus | null;
  readonly close?: BrowserCloseStatus | null;
  readonly close_revision?: number;
  readonly attached: boolean;
  readonly target_id: string | null;
  readonly generation: number | null;
  readonly url?: string;
  readonly title?: string;
  readonly reason?: string;
  readonly error?: string;
  readonly loading: boolean;
  readonly can_go_back: boolean;
  readonly can_go_forward: boolean;
  readonly observation: BrowserObservation | null;
  readonly navigation: BrowserNavigationReceipt | null;
  readonly input_owner: BrowserOwnership;
  readonly tabs: readonly BrowserTab[];
  readonly active_tab_id: string;
  readonly block_popups_in_private_tabs?: boolean;
  readonly history: readonly BrowserHistoryEntry[];
  readonly history_status: BrowserHistoryStatus | null;
  readonly history_error: string;
  readonly bookmarks: readonly BrowserBookmark[];
  readonly answers: readonly BrowserAnswerReference[];
  readonly page_permissions?: readonly BrowserPagePermission[];
  readonly popups?: readonly BrowserPopup[];
  readonly js_dialogs?: readonly BrowserJSDialog[];
  readonly page_permission_rules?: readonly PagePermissionRule[];
  readonly downloads?: readonly BrowserDownload[];
  readonly find?: BrowserFind | null;
  readonly keyboard_shortcut?: BrowserKeyboardShortcut | null;
  readonly source_progress?: BrowserSourceProgress | null;
  readonly secure?: BrowserSecureStatus | null;
  /** Numbers this state for the shell's secure-text report (browserSecureText.ts). */
  readonly secure_text_seq?: number;
  /** Links the OS handed this host; the page shows the Browser stage when it grows. */
  readonly external_open_seq?: number;
}

export const unavailableInputOwner: BrowserOwnership = {
  revision: 0, state: 'unavailable', auto_acquire: false, owner: null, previous_owner: null,
  resumable: false, expires_at: null, cause: 'Browser ownership has not been observed.', effect_unobserved: false,
  latch_durability: 'unknown', latch_durability_revision: 0,
};

export const initialBrowserState: BrowserViewState = {
  attached: false, target_id: null, generation: null, loading: false,
  can_go_back: false, can_go_forward: false, observation: null, navigation: null,
  input_owner: unavailableInputOwner,
  tabs: [], active_tab_id: '', history: [], history_status: null, history_error: '', bookmarks: [], page_permissions: [], popups: [], js_dialogs: [],
  page_permission_rules: [], downloads: [], find: null, answers: [], keyboard_shortcut: null, source_progress: null, secure: null,
};

export const stateEventOf = (payload: unknown): BrowserStateEvent => payload as BrowserStateEvent;
export const controlResultOf = (payload: unknown): BrowserControlResult => payload as BrowserControlResult;

export function viewFromEvent(event: BrowserStateEvent): BrowserViewState {
  return { ...event, history_error: '' };
}

/**
 * A state reply carries the same facts as the event, with empty lists and
 * absent optional fields left out by the host.
 */
export function viewFromResult(result: BrowserControlResult): BrowserViewState {
  return {
    session_save: result.session_save, close: result.close, close_revision: result.close_revision,
    attached: result.attached, target_id: result.target_id, generation: result.generation,
    url: result.url ?? result.observation.url, title: result.title ?? result.observation.title,
    loading: result.loading, can_go_back: result.can_go_back, can_go_forward: result.can_go_forward,
    error: result.error, observation: result.observation, navigation: result.navigation ?? null,
    input_owner: result.input_owner, tabs: result.tabs ?? [], active_tab_id: result.active_tab_id ?? '',
    block_popups_in_private_tabs: result.block_popups_in_private_tabs,
    history: result.history ?? [], history_status: result.history_status, history_error: '', bookmarks: result.bookmarks ?? [],
    answers: result.answers ?? [], page_permissions: result.page_permissions ?? [], popups: result.popups ?? [], js_dialogs: result.js_dialogs ?? [],
    page_permission_rules: result.page_permission_rules ?? [], downloads: result.downloads ?? [], find: result.find ?? null,
    keyboard_shortcut: result.keyboard_shortcut ?? null, source_progress: result.source_progress ?? null, secure: result.secure ?? null,
    secure_text_seq: result.secure_text_seq,
  };
}
