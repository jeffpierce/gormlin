import { type FocusEvent, type FormEvent, type ReactElement, useEffect, useId, useMemo, useRef, useState } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import type { BrowserAskTarget, BrowserAnswerState } from './useBrowserAnswer';
import { ADDRESS_SCHEME, BrowserOneFieldSuggestions, intentLabel, navigateURL, nextIntent, searchURL, type BrowserIntent, type BrowserOneFieldSuggestion } from './BrowserOneField';
import { BrowserTrail } from './BrowserTrail';
import { BrowserAnswerPage } from './BrowserAnswerPage';
import { BrowserBookmarks } from './BrowserBookmarks';
import { BrowserCommandMenu } from './BrowserCommandMenu';
import { TabIcon } from './BrowserTabIcon';
import { BrowserZoomBadge } from './BrowserZoomBadge';
import { browserHasFocus } from './browserFocus';
import { BrowserDownloads } from './BrowserDownloads';
import { BrowserExtensions } from './BrowserExtensions';
import { BrowserFindBar } from './BrowserFindBar';
import { BrowserPageAccess } from './BrowserPageAccess';
import { WebMCPSiteTools } from './WebMCPSiteTools';
import { BrowserTabMenu } from './BrowserTabMenu';
import { useBrowserShortcutReceipts, useBrowserShortcuts } from './useBrowserShortcuts';
import { consumeBrowserKeyboardReceipt } from './browserKeyboardState';
import { requestNativeFocusExit } from '../shell/useFocusZones';
import { Tabs } from '../primitives/tabs';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import './BrowserChrome.css';

export interface BrowserChromeProps {
  readonly state: BrowserViewState; readonly draft: string; readonly onDraftChange: (value: string) => void;
  readonly searchURLPrefix: string | null;
  readonly onEditingChange?: (editing: boolean) => void;
  readonly onSubmit: (event: FormEvent<HTMLFormElement>) => void;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
  readonly navigationDisabled: boolean; readonly navigationBusy: boolean; readonly busyActions: ReadonlySet<BrowserControlAction>;
  readonly onAsk?: (prompt: string, observedURL: string, conversationId?: string) => string | null;
  readonly askTargets?: readonly BrowserAskTarget[]; readonly askTargetId?: string | null;
  readonly answer?: BrowserAnswerState | null;
  readonly trailCollapsed: boolean; readonly trailWidth: number; readonly trailMaxWidth: number;
  readonly onToggleTrail: () => void; readonly onTrailWidthChange: (width: number) => void; readonly onTrailWidthCommit: (width: number) => void;
}

function isHTTPS(url?: string): boolean { return url?.startsWith('https://') === true; }
function CloseIcon(): ReactElement { return <svg viewBox="0 0 14 14" aria-hidden="true"><path d="m3 3 8 8M11 3l-8 8" /></svg>; }
function PlusIcon(): ReactElement { return <svg viewBox="0 0 14 14" aria-hidden="true"><path d="M7 2v10M2 7h10" /></svg>; }
function ArrowIcon({ direction }: { readonly direction: 'back' | 'forward' }): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d={direction === 'back' ? 'm10 3-5 5 5 5' : 'm6 3 5 5-5 5'} /></svg>; }
function ReloadIcon(): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M13 7a5 5 0 1 0 1 3" /><path d="M13 3v4H9" /></svg>; }
function HomeIcon(): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2 7.5L8 2l6 5.5V13a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1V7.5z" strokeWidth="1.3" strokeLinejoin="round" /><path d="M6.5 14V10h3v4" strokeWidth="1.3" strokeLinejoin="round" /></svg>; }
function LockIcon(): ReactElement { return <svg viewBox="0 0 14 14" aria-hidden="true"><rect x="2" y="6" width="10" height="7" rx="1" /><path d="M4 6V4.5a3 3 0 0 1 6 0V6" /></svg>; }
function SendIcon(): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="m3 13 10-5L3 3l2 5-2 5ZM5 8h8" /></svg>; }
function BookmarkIcon({ filled }: { readonly filled: boolean }): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true" className={filled ? 'browser-chrome__bookmark-icon--filled' : undefined}><path d="M8 1.8 9.9 5.65l4.25.62-3.08 3 .73 4.23L8 11.5l-3.8 2 .73-4.23-3.08-3 4.25-.62L8 1.8Z" /></svg>; }
function AnswerIcon(): ReactElement { return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="m8 2 1.4 4.6L14 8l-4.6 1.4L8 14l-1.4-4.6L2 8l4.6-1.4L8 2Z" /></svg>; }

export function BrowserChrome({ state, draft, onDraftChange, onEditingChange, onSubmit, onAction, navigationDisabled, navigationBusy, busyActions, onAsk, askTargets = [], askTargetId = null, answer, trailCollapsed, trailWidth, trailMaxWidth, onToggleTrail, onTrailWidthChange, onTrailWidthCommit, searchURLPrefix }: BrowserChromeProps): ReactElement {
  const [modeOverride, setModeOverride] = useState<BrowserIntent | null>(null);
  const [editing, setEditing] = useState(false);
  const [highlightedSuggestionId, setHighlightedSuggestionId] = useState<string | null>(null);
  const [notice, setNotice] = useState('');
  const [downloadsOpen, setDownloadsOpen] = useState(false);
  const [bookmarksOpen, setBookmarksOpen] = useState(false);
  const [siteRulesOpen, setSiteRulesOpen] = useState(false);
  const [findOpen, setFindOpen] = useState(false);
  const [findFocus, setFindFocus] = useState(0);
  const [tabMenu, setTabMenu] = useState<{ readonly x: number; readonly y: number; readonly tabId: string } | null>(null);
  const listboxId = useId();
  const sendRef = useRef<HTMLButtonElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const retryFocus = useRef(false);
  const popupRef = useRef<HTMLDivElement>(null);
  const toolbarRef = useRef<HTMLFormElement>(null);
  const pendingAddressReceipt = useRef('');
  const inputDisabled = !state.attached || state.target_id === null || state.generation === null;
  const bookmarked = state.bookmarks.some((bookmark) => bookmark.url === state.url);
  const answerSelected = answer !== null && answer !== undefined && answer.activeAnswerId !== null;
  const nativeLoading = !answerSelected && state.loading;
  const lifecycle: BrowserControlAction = nativeLoading ? 'stop' : 'reload';
  const typed = draft.trim();
  const explicitCommand = typed.startsWith('>') ? typed.slice(1).trim() : typed;
  const explicitSearch = typed.startsWith('/') ? typed.slice(1).trim() : '';
  const explicitAgent = typed.startsWith('@') ? typed.slice(1).trim() : '';
  const observedURL = answerSelected ? answer.observedURL : state.url;
  const activeTarget = askTargets.find((target) => target.conversationId === (answerSelected ? answer.conversationId : askTargetId));
  const defaultAskTarget = activeTarget ?? (!answerSelected && askTargets.length === 1 ? askTargets[0] : undefined);
  const addressLike = !/^[@/>]/.test(typed) && (ADDRESS_SCHEME.test(typed) || (typed.includes('.') && !/\s/.test(typed)));
  const inferredMode: BrowserIntent = addressLike ? 'page' : typed.startsWith('>') ? 'command' : typed.startsWith('@') ? 'ask'
    : defaultAskTarget !== undefined && /^(why|what|how|when|where|who|explain|summari[sz]e|compare|can|should)\b|\?$/.test(typed.toLowerCase()) ? 'ask' : 'page';
  const mode = typed.startsWith('>') ? 'command' : typed.startsWith('@') ? 'ask' : typed.startsWith('/') ? 'page' : modeOverride ?? inferredMode;
  const answerResting = answerSelected && !editing;
  const answerFieldValue = answerResting ? answer.prompt || answer.observedURL : draft;
  const markEditing = (value: boolean): void => { setEditing(value); onEditingChange?.(value); };
  const beginInputEditing = (): void => {
    if (answerResting) onDraftChange('');
    markEditing(true);
  };
  const selectAddress = (input: HTMLInputElement): void => {
    const value = input.value;
    input.select();
    // Focus and the suggestion popup can re-render the controlled input after
    // this click. Restore selection after that render unless typing began.
    requestAnimationFrame(() => {
      if (document.activeElement === input && input.value === value) input.select();
    });
  };
  const clearSelectedAnswer = (): void => { if (answerSelected) answer?.onSelectAnswer(''); };
  const dispatchNavigation = (action: BrowserControlAction, url?: string, options?: BrowserControlOptions): void => {
    // A new tab acts on no tab: it goes to the host, which creates it or says why not.
    const human = state.input_owner.state === 'human', targeted = state.target_id !== null && state.generation !== null;
    if (navigationDisabled && !(action === 'new_tab' && human && targeted)) {
      setNotice(!human ? 'Browser input is unavailable until human ownership is observed.' : `Browser is not attached${state.reason ? `: ${state.reason}` : ''}.`);
      return;
    }
    clearSelectedAnswer(); onAction(action, url, options);
  };
  const handleFocusBoundaryBlur = (event: FocusEvent<HTMLElement>): void => {
    const next = event.relatedTarget;
    if (next instanceof Node && (toolbarRef.current?.contains(next) || popupRef.current?.contains(next))) return;
    markEditing(false);
  };
  const runCommand = (value: string): boolean => {
    const command = value.trim().toLowerCase();
    if (command === 'reload' || command === 'reload page') { dispatchNavigation('reload'); return true; }
    if (command === 'home' || command === 'go home') { dispatchNavigation('home'); return true; }
    if (command === 'stop' || command === 'stop loading') { onAction('stop'); return true; }
    if (command === 'open new tab' || command === 'new tab') { dispatchNavigation('new_tab', 'about:blank'); return true; }
    if (command === 'reopen closed tab') { dispatchNavigation('reopen_closed_tab'); return true; }
    if (command === 'pin current tab' || command === 'unpin current tab') { const tab = state.tabs.find((candidate) => candidate.id === state.active_tab_id); if (tab) { onAction('set_tab_pinned', undefined, { tab_id: tab.id, pinned: !tab.pinned }); return true; } }
    return false;
  };
  const matchingTargets = askTargets.filter((target) => {
    const address = explicitAgent.toLowerCase();
    const id = target.agentId.toLowerCase(); const label = target.label.toLowerCase();
    return address === id || address.startsWith(id + ' ') || address === label || address.startsWith(label + ' ');
  });
  const promptForTarget = (target: BrowserAskTarget): string => {
    if (!typed.startsWith('@')) return typed;
    const address = typed.slice(1).trim();
    const names = [target.agentId, target.label].sort((a, b) => b.length - a.length);
    const name = names.find((candidate) => address.toLowerCase() === candidate.toLowerCase() || address.toLowerCase().startsWith(candidate.toLowerCase() + ' '));
    return (name === undefined ? address : address.slice(name.length)).trim() || 'Summarize this page.';
  };
  const suggestions = useMemo<readonly BrowserOneFieldSuggestion[]>(() => {
    const rows: BrowserOneFieldSuggestion[] = [];
    const forcedAsk = typed.startsWith('@');
    const forcedSearch = typed.startsWith('/');
    const forcedCommand = typed.startsWith('>') || (mode === 'command' && !forcedAsk && !forcedSearch);
    if (!forcedSearch && !forcedCommand && onAsk !== undefined) {
      const targets = forcedAsk ? matchingTargets : [...(defaultAskTarget ? [defaultAskTarget] : []), ...askTargets.filter((target) => target.conversationId !== defaultAskTarget?.conversationId)];
      if (observedURL && (!forcedAsk || targets.length === 1)) rows.push(...targets.slice(0, 3).map((target) => ({ id: `ask:${target.conversationId}`, label: `Ask ${target.label} about this page`, detail: observedURL, group: 'ASK' as const, kind: 'ask' as const, value: target.conversationId })));
      else if (forcedAsk || mode === 'ask') rows.push({ id: 'ask:unavailable', label: 'Choose an exact agent target', detail: !observedURL ? 'No observed page is available to ask about.' : targets.length > 1 ? 'More than one provided target matches this address.' : 'No provided target matches this address.', group: 'ASK', kind: 'unavailable', disabled: true });
    }
    if (forcedAsk) return rows;
    const needle = forcedSearch ? explicitSearch : typed;
    if (!forcedSearch && !forcedCommand) {
      const nav = [...state.tabs.map((tab) => ({ id: `tab:${tab.id}`, label: tab.title || 'New tab', detail: tab.url, group: 'NAVIGATE' as const, kind: 'tab' as const, value: tab.url, tabId: tab.id })), ...state.bookmarks.map((entry) => ({ id: `bookmark:${entry.id}`, label: entry.title || entry.url, detail: entry.url, group: 'NAVIGATE' as const, kind: 'bookmark' as const, value: entry.url })), ...state.history.map((entry) => ({ id: `history:${entry.id}`, label: entry.title || entry.url, detail: entry.url, group: 'NAVIGATE' as const, kind: 'history' as const, value: entry.url }))];
      if (addressLike) { const target = navigateURL(typed, searchURLPrefix); if (target) rows.push({ id: `navigate:${typed}`, label: 'Navigate to entered address', detail: typed, group: 'NAVIGATE', kind: 'navigate', value: target }); }
      rows.push(...nav.filter((row) => `${row.label} ${row.detail}`.toLowerCase().includes(needle.toLowerCase())).slice(0, 5));
    }
    if (!forcedCommand && needle !== '' && searchURLPrefix) {
      let engine = 'configured engine';
      try { engine = new URL(searchURLPrefix).hostname; } catch { /* Config validation reports malformed prefixes at save time. */ }
      rows.push({ id: `search:${needle}`, label: `Search ${engine} for “${needle}”`, detail: 'Web search', group: 'SEARCH', kind: 'search', value: needle });
    }
    if (forcedSearch) return rows;
    const commands: [string, string, BrowserControlAction][] = nativeLoading ? [['Stop loading', 'stop loading', 'stop']] : [['Reload page', 'reload page', 'reload']];
    commands.push(['Go home', 'go home', 'home'], ['Open new tab', 'open new tab', 'new_tab'], ['Reopen closed tab', 'reopen closed tab', 'reopen_closed_tab']);
    if (state.active_tab_id) commands.push([state.tabs.find((tab) => tab.id === state.active_tab_id)?.pinned ? 'Unpin current tab' : 'Pin current tab', 'pin current tab', 'set_tab_pinned']);
    rows.push(...commands.filter(([label, value]) => forcedCommand ? explicitCommand === '' || `${label} ${value}`.toLowerCase().includes(explicitCommand.toLowerCase()) : `${label} ${value}`.toLowerCase().includes(typed.toLowerCase())).map(([label, value, action]) => ({ id: `command:${value}`, label, detail: `browser:${action}${action === 'reopen_closed_tab' ? ' · Ctrl+Shift+T' : ''}`, group: 'COMMAND' as const, kind: 'command' as const, value })));
    return rows.slice(0, 12);
  }, [addressLike, askTargets, defaultAskTarget, explicitCommand, explicitSearch, matchingTargets, mode, nativeLoading, onAsk, observedURL, searchURLPrefix, state, typed]);
  const recommendedKind = typed.startsWith('>') || mode === 'command' ? 'command' : typed.startsWith('@') || (mode === 'ask' && defaultAskTarget) ? 'ask' : addressLike ? 'navigate' : 'search';
  const recommendedIndex = suggestions.findIndex((suggestion) => !suggestion.disabled && suggestion.kind === recommendedKind && (suggestion.kind !== 'ask' || typed.startsWith('@') || suggestion.value === defaultAskTarget?.conversationId));
  const highlightedIndex = suggestions.findIndex((suggestion) => !suggestion.disabled && suggestion.id === highlightedSuggestionId);
  const suggestionIndex = highlightedIndex >= 0 ? highlightedIndex : recommendedIndex >= 0 ? recommendedIndex : suggestions.findIndex((suggestion) => !suggestion.disabled);
  const selectedSuggestion = suggestionIndex >= 0 ? suggestions[suggestionIndex] : undefined;
  const selectedTarget = selectedSuggestion?.kind === 'ask' ? askTargets.find((target) => target.conversationId === selectedSuggestion.value) : undefined;
  const toolbarLabel = answerResting ? 'Answer' : selectedSuggestion?.kind === 'ask' ? (selectedTarget ? 'Ask ' + selectedTarget.label : 'Ask') : selectedSuggestion?.kind === 'search' ? 'Search' : selectedSuggestion?.kind === 'command' ? 'Command' : intentLabel(mode);
  const historyNotice = Boolean(state.history_status?.read_error || state.history_status?.write_error || state.history_status?.truncated || state.history_status?.loading || state.history_error || busyActions.has('retry_history'));
  const suggestionOpen = editing && ((typed !== '' || mode === 'command') && suggestions.length > 0 || historyNotice);
  useEffect(() => {
    if (!retryFocus.current || busyActions.has('retry_history')) return;
    retryFocus.current = false;
    if (document.activeElement === document.body || document.activeElement?.closest('.browser-one-field__retry')) inputRef.current?.focus();
  }, [busyActions, state.history_status?.revision]);
  useEffect(() => {
    const shortcut = state.keyboard_shortcut;
    if (!shortcut || shortcut.outcome !== 'forwarded'
      || !['focus_address', 'focus_chatbar', 'focus_zone_next', 'focus_zone_previous'].includes(shortcut.action)
      || shortcut.target_id !== state.target_id || shortcut.generation !== state.generation
      || !consumeBrowserKeyboardReceipt(shortcut.receipt_id)) return;
    if (shortcut.action === 'focus_zone_next' || shortcut.action === 'focus_zone_previous') {
      requestNativeFocusExit(shortcut.action === 'focus_zone_previous'); return;
    }
    if (shortcut.action === 'focus_chatbar') { window.focus(); inputRef.current?.focus(); return; }
    pendingAddressReceipt.current = shortcut.receipt_id;
    onDraftChange(state.url ?? ''); markEditing(true);
  }, [onDraftChange, state.generation, state.keyboard_shortcut?.receipt_id, state.target_id, state.url]);
  useEffect(() => {
    const receiptID = state.keyboard_shortcut?.receipt_id;
    if (receiptID === undefined || pendingAddressReceipt.current !== receiptID) return;
    const input = inputRef.current;
    if (input === null) return;
    const frame = requestAnimationFrame(() => {
      if (pendingAddressReceipt.current !== receiptID || inputRef.current !== input) return;
      window.focus(); input.focus(); input.select(); pendingAddressReceipt.current = '';
      recordDiagnosticMetadata('browser.keyboard.focus', { receipt_id: receiptID,
        target_id: state.target_id, generation: state.generation, requested: true,
        focused: document.activeElement === input, document_has_focus: document.hasFocus() });
    });
    return () => cancelAnimationFrame(frame);
  }, [draft, state.generation, state.keyboard_shortcut?.receipt_id, state.target_id]);
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!browserHasFocus() || event.defaultPrevented || !(event.ctrlKey || event.metaKey) || event.altKey) return;
      const key = event.key.toLowerCase();
      if (key === 'l') {
        event.preventDefault(); event.stopPropagation();
        beginInputEditing(); onDraftChange(state.url ?? ''); markEditing(true);
        requestAnimationFrame(() => { window.focus(); inputRef.current?.focus(); inputRef.current?.select(); }); return;
      }
      if (key === 'w' && !event.shiftKey) {
        if (answerSelected && answer) { event.preventDefault(); event.stopPropagation(); answer.onCloseAnswer(answer.activeAnswerId ?? answer.answerId); return; }
        if (!navigationDisabled && state.active_tab_id !== '') { event.preventDefault(); event.stopPropagation(); onAction('close_tab', undefined, { tab_id: state.active_tab_id }); }
        return;
      }
      if (navigationDisabled) return;
      if (key === 't') {
        event.preventDefault(); event.stopPropagation();
        if (answerSelected) answer?.onSelectAnswer('');
        onAction(event.shiftKey ? 'reopen_closed_tab' : 'new_tab', event.shiftKey ? undefined : 'about:blank');
      }
    };
    window.addEventListener('keydown', onKeyDown); return () => window.removeEventListener('keydown', onKeyDown);
  }, [answer, answerSelected, navigationDisabled, onAction, state.active_tab_id, state.url, onDraftChange]);
  const panelHandlers = { openFind: () => { setFindOpen(true); setFindFocus((n) => n + 1); }, openDownloads: () => setDownloadsOpen(true), openBookmarks: () => setBookmarksOpen(true), showHistory: () => { if (trailCollapsed) onToggleTrail(); } };
  useBrowserShortcuts({ state, navigationDisabled, onAction, ...panelHandlers });
  useBrowserShortcutReceipts(state, panelHandlers);
  const closeFind = (): void => { setFindOpen(false); onAction('stop_find'); };
  useEffect(() => { setFindOpen(false); setTabMenu(null); }, [state.active_tab_id]);
  const moveSuggestion = (direction: 1 | -1): void => {
    const enabled = suggestions.map((suggestion, index) => suggestion.disabled ? -1 : index).filter((index) => index >= 0);
    if (enabled.length === 0) return;
    const position = enabled.indexOf(suggestionIndex);
    const next = enabled[(position + direction + enabled.length) % enabled.length];
    setHighlightedSuggestionId(suggestions[next].id);
  };
  const activate = (suggestion: BrowserOneFieldSuggestion): void => {
    if (suggestion.disabled) { setNotice(suggestion.detail); return; }
    if (navigationDisabled) { setNotice('Browser input is unavailable until human ownership is observed.'); return; }
    markEditing(false); setHighlightedSuggestionId(null); sendRef.current?.focus();
    if (suggestion.kind === 'command') { if (!runCommand(suggestion.value ?? '')) setNotice('That browser command is unavailable.'); return; }
    if (suggestion.kind === 'tab' && suggestion.tabId) { dispatchNavigation('switch_tab', undefined, { tab_id: suggestion.tabId }); return; }
    if (suggestion.kind === 'ask' && onAsk && observedURL) { const target = askTargets.find((candidate) => candidate.conversationId === suggestion.value); if (target) onAsk(promptForTarget(target), observedURL, target.conversationId); return; }
    if (suggestion.kind === 'search') { const url = searchURL(suggestion.value ?? '', searchURLPrefix); if (url) dispatchNavigation('navigate', url); return; }
    if (suggestion.kind === 'navigate' || suggestion.kind === 'history' || suggestion.kind === 'bookmark') { dispatchNavigation('navigate', suggestion.value); return; }
    setNotice('No exact agent target is attached for this address.');
  };
  const submit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (answerResting) { beginInputEditing(); return; }
    if (navigationDisabled) { setNotice('Browser input is unavailable until human ownership is observed.'); return; }
    const selected = selectedSuggestion;
    if (selected) { activate(selected); return; }
    if (mode === 'ask' && typed !== '') { const target = typed.startsWith('@') ? (matchingTargets.length === 1 ? matchingTargets[0] : undefined) : defaultAskTarget; if (target && onAsk && observedURL) onAsk(promptForTarget(target), observedURL, target.conversationId); else setNotice('Choose an exact agent target and observed page before asking.'); markEditing(false); return; }
    if (mode === 'command' || typed.startsWith('>')) { if (!runCommand(explicitCommand)) setNotice('That browser command is unavailable.'); markEditing(false); return; }
    if (typed !== '') { const url = typed.startsWith('/') ? searchURL(explicitSearch, searchURLPrefix) : navigateURL(typed, searchURLPrefix); if (url) dispatchNavigation('navigate', url); markEditing(false); return; }
    onSubmit(event); markEditing(false);
  };
  const followUp = (): void => {
    onDraftChange(''); setModeOverride('ask'); setHighlightedSuggestionId(null); setNotice('');
    markEditing(true); inputRef.current?.focus();
  };
  const tabItems = [...state.tabs.map((tab) => ({ id: `page:${tab.id}`, label: tab.title || 'New tab', ariaLabel: tab.loading ? `${tab.title || 'New tab'}, loading` : tab.title || 'New tab', icon: <TabIcon loading={tab.loading} faviconURL={tab.favicon_url} />, width: tab.pinned ? 44 : tab.id === state.active_tab_id ? 180 : 140, pinned: tab.pinned, onClose: tab.pinned ? undefined : () => onAction('close_tab', undefined, { tab_id: tab.id }), onContextMenu: (anchor: { readonly x: number; readonly y: number }) => setTabMenu({ ...anchor, tabId: tab.id }) })), ...(answer?.tabs.map((item) => ({ id: `answer:${item.answerId}`, label: `Answer · ${item.state}`, ariaLabel: `Answer ${item.state}`, icon: <AnswerIcon />, width: 180, onClose: () => answer.onCloseAnswer(item.answerId) })) ?? [])];
  const activeTabId = answerSelected && answer?.activeAnswerId ? `answer:${answer.activeAnswerId}` : `page:${state.active_tab_id}`;
  return <><div className="browser-chrome"><BrowserTrail state={state} answer={answer} onAction={onAction} navigationDisabled={navigationDisabled} collapsed={trailCollapsed} width={trailWidth} maxWidth={trailMaxWidth} onToggle={onToggleTrail} onWidthChange={onTrailWidthChange} onWidthCommit={onTrailWidthCommit} /><div className="browser-chrome__main"><div className="browser-chrome__tabs">{trailCollapsed && <button type="button" className="browser-chrome__history-toggle target-size" aria-label="Show browser history" aria-expanded={false} onClick={onToggleTrail}>Show history</button>}<Tabs tabs={tabItems} activeTabId={activeTabId} onActiveTabChange={(id) => { if (id.startsWith('answer:')) answer?.onSelectAnswer(id.slice(7)); else { dispatchNavigation('switch_tab', undefined, { tab_id: id.slice(5) }); } }} nativePageOverlay onReorder={(id, to) => { if (id.startsWith('page:') && to < state.tabs.length) dispatchNavigation('move_tab', undefined, { tab_id: id.slice(5), to_index: to }); }} ariaLabel="Browser tabs" className="browser-chrome__tab-primitive" /><span className="browser-chrome__tab-count" aria-label={`${state.tabs.length} browser tabs`}>{state.tabs.length}</span><button type="button" className="browser-chrome__new-tab target-size" aria-label="Open new tab" onClick={() => dispatchNavigation('new_tab', 'about:blank')}><PlusIcon /></button></div>
        <form ref={toolbarRef} className="browser-chrome__toolbar" onSubmit={submit} onBlur={handleFocusBoundaryBlur} aria-label={`${toolbarLabel} browser input`}><div className="browser-chrome__nav-buttons"><button type="button" className="browser-chrome__icon-button target-size" aria-label="Back" disabled={navigationDisabled || !state.can_go_back || navigationBusy} onClick={() => dispatchNavigation('back')}><span className="browser-chrome__nav-visual"><ArrowIcon direction="back" /></span></button><button type="button" className="browser-chrome__icon-button target-size" aria-label="Forward" disabled={navigationDisabled || !state.can_go_forward || navigationBusy} onClick={() => dispatchNavigation('forward')}><span className="browser-chrome__nav-visual"><ArrowIcon direction="forward" /></span></button><button type="button" className="browser-chrome__icon-button target-size" aria-label={nativeLoading ? 'Stop loading' : 'Reload'} disabled={navigationDisabled || busyActions.has(lifecycle) || (!nativeLoading && state.url === undefined)} onClick={() => dispatchNavigation(lifecycle)}><span className="browser-chrome__nav-visual">{nativeLoading ? <CloseIcon /> : <ReloadIcon />}</span></button><button type="button" className="browser-chrome__icon-button target-size" aria-label="Home" disabled={navigationDisabled || navigationBusy} onClick={() => dispatchNavigation('home')}><span className="browser-chrome__nav-visual"><HomeIcon /></span></button></div><div className="browser-chrome__chatbar" data-editing={editing} data-intent={mode}><button type="button" className="browser-chrome__mode target-size" aria-label={`Current intent ${toolbarLabel}; click to cycle`} onClick={() => { if (answerSelected) beginInputEditing(); setModeOverride(nextIntent(mode)); setHighlightedSuggestionId(null); }}>{toolbarLabel}<kbd>Tab</kbd></button>{!answerSelected && isHTTPS(state.url) && <span className="browser-chrome__lock" aria-label="HTTPS page"><LockIcon /></span>}<input ref={inputRef} value={answerFieldValue} onChange={(event) => { beginInputEditing(); setHighlightedSuggestionId(null); setNotice(''); onDraftChange(event.target.value); }} onFocus={(event) => { beginInputEditing(); selectAddress(event.currentTarget); }} onClick={(event) => selectAddress(event.currentTarget)} onKeyDown={(event) => { if (event.key === 'Escape') { event.preventDefault(); if (suggestionOpen) markEditing(false); else { onDraftChange(state.url ?? ''); setHighlightedSuggestionId(null); markEditing(false); event.currentTarget.blur(); } return; } if (event.key === 'Tab') { if (sendRef.current?.disabled) { setModeOverride(nextIntent(mode, event.shiftKey)); setHighlightedSuggestionId(null); markEditing(true); return; } event.preventDefault(); setModeOverride(nextIntent(mode, event.shiftKey)); setHighlightedSuggestionId(null); markEditing(true); sendRef.current?.focus(); return; } if (event.key === 'ArrowDown' && suggestionOpen) { event.preventDefault(); moveSuggestion(1); return; } if (event.key === 'ArrowUp' && suggestionOpen) { event.preventDefault(); moveSuggestion(-1); return; } if (event.key === 'Enter' && suggestionOpen) { event.preventDefault(); const selected = selectedSuggestion; if (selected) activate(selected); else if (typed.startsWith('@')) setNotice('Choose an exact agent target before asking.'); } }} data-browser-chatbar-input="true" role="combobox" aria-label={toolbarLabel} aria-autocomplete="list" aria-expanded={suggestionOpen} aria-controls={suggestionOpen ? listboxId : undefined} aria-activedescendant={suggestionOpen && suggestionIndex >= 0 ? `${listboxId}-${suggestionIndex}` : undefined} placeholder={mode === 'ask' ? 'Ask about this page' : mode === 'command' ? 'Type a browser command' : (state.url ?? 'Search or enter URL')} spellCheck={false} disabled={inputDisabled} /><BrowserZoomBadge zoom={state.page_zoom} /><button ref={sendRef} type="submit" className="browser-chrome__send target-size" aria-label={toolbarLabel} disabled={answerResting || navigationDisabled || navigationBusy || typed === ''}><SendIcon /></button></div><button type="button" className="browser-chrome__icon-button target-size" aria-label={bookmarked ? 'Remove bookmark' : 'Bookmark current page'} aria-pressed={bookmarked} disabled={navigationDisabled || state.url === undefined || state.url === 'about:blank'} onClick={() => onAction('toggle_bookmark')}><BookmarkIcon filled={bookmarked} /></button><BrowserDownloads downloads={state.downloads ?? []} open={downloadsOpen} disabled={navigationDisabled} onOpenChange={setDownloadsOpen} onAction={onAction} /><BrowserExtensions /><WebMCPSiteTools /><BrowserCommandMenu state={state} nativeLoading={nativeLoading} onBookmarks={() => setBookmarksOpen(true)} onSitePermissions={() => setSiteRulesOpen(true)} onNavigate={dispatchNavigation} onAction={onAction} /></form>
        {suggestionOpen && <div ref={popupRef} className="browser-one-field__popup" data-browser-overlay="suggestions" data-browser-overlay-rect="suggestions" onBlur={handleFocusBoundaryBlur}><BrowserOneFieldSuggestions id={listboxId} suggestions={suggestions} activeIndex={suggestionIndex} historyStatus={state.history_status} historyError={state.history_error} historyBusy={busyActions.has('retry_history')} onRetryHistory={() => { retryFocus.current = true; onAction('retry_history'); }} onActivate={activate} /></div>}{notice !== '' && <div className="browser-chrome__mode-notice" role="status">{notice}</div>}
        <BrowserPageAccess prompts={state.page_permissions ?? []} popups={state.popups ?? []} rules={state.page_permission_rules ?? []} rulesOpen={siteRulesOpen} onRulesClose={() => setSiteRulesOpen(false)} activeTabId={state.active_tab_id} disabled={navigationDisabled} onAction={onAction} />
        {bookmarksOpen && <BrowserBookmarks bookmarks={state.bookmarks} disabled={navigationDisabled} onClose={() => setBookmarksOpen(false)} onAction={(action, url, options) => (action === 'navigate' ? dispatchNavigation(action, url, options) : onAction(action, url, options))} />}
        {findOpen && <BrowserFindBar find={state.find ?? null} focusRequest={findFocus} disabled={navigationDisabled} onAction={onAction} onClose={closeFind} />}
        {tabMenu !== null && state.tabs.some((tab) => tab.id === tabMenu.tabId) && <BrowserTabMenu anchor={tabMenu} tab={state.tabs.find((tab) => tab.id === tabMenu.tabId)!} openTabs={state.tabs.length} disabled={navigationDisabled} onAction={onAction} onClose={() => setTabMenu(null)} />}
      </div></div>
    {answerSelected && answer && <BrowserAnswerPage answer={answer} onOpenLink={(url) => dispatchNavigation('new_tab', url)} onFollowUp={followUp} followUpDisabled={navigationDisabled || onAsk === undefined || activeTarget === undefined} />}
  </>;
}

export default BrowserChrome;
