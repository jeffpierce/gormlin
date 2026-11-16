import { type FocusEvent, type FormEvent, type KeyboardEvent as ReactKeyboardEvent, type ReactElement, useEffect, useId, useMemo, useRef, useState } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { addressURL, BrowserOneFieldSuggestions, intentLabel, navigateURL, nextIntent, searchURL, type BrowserIntent, type BrowserOneFieldSuggestion } from './BrowserOneField';
import { BrowserTrail } from './BrowserTrail';
import { BrowserAnswerPage } from './BrowserAnswerPage';
import { BrowserBookmarks } from './BrowserBookmarks';
import { BrowserCommandMenu } from './BrowserCommandMenu';
import { BrowserZoomBadge } from './BrowserZoomBadge';
import { BrowserDownloads } from './BrowserDownloads';
import { BrowserExtensions } from './BrowserExtensions';
import { BrowserFindBar } from './BrowserFindBar';
import { BrowserPageAccess } from './BrowserPageAccess';
import { WebMCPSiteTools } from './WebMCPSiteTools';
import { BrowserTabMenu } from './BrowserTabMenu';
import { useBrowserPanels, usePageActivated } from './useBrowserPanels';
import { useBrowserShortcutReceipts, useBrowserShortcuts } from './useBrowserShortcuts';
import { Tabs } from '../primitives/tabs';
import { AnswerIcon, ArrowRightIcon, BookmarkIcon, LockIcon, SendIcon } from './browserChromeIcons';
import { promptFor } from './browserChromePrompt';
import { barHint } from './browserChromeHint';
import { BrowserNavButtons } from './BrowserNavButtons';
import { useBrowserShortcutFocus } from './useBrowserShortcutFocus';
import { useBrowserChromeKeys } from './useBrowserChromeKeys';
import { buildSuggestions } from './browserChromeSuggestions';
import { buildTabItems } from './browserTabItems';
import { BrowserNewTabButtons } from './BrowserNewTabButtons';
import { BrowserSecureBadge } from './BrowserSecureStatusLine';
import { BrowserPersistenceStatus } from './BrowserPersistenceStatus';
import { reportFocusAfterSubmit } from './browserFocusReceipt';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';
import type { BrowserChromeProps } from './BrowserChromeProps';
import './BrowserChrome.css';
export type { BrowserChromeProps };

function isHTTPS(url?: string): boolean { return url?.startsWith('https://') === true; }
const INPUT_LOCKED = 'An agent is using the browser. Take the wheel to type here.';

export function BrowserChrome({
  state, draft, onDraftChange, onEditingChange, onSubmit, onAction, navigationDisabled, dismissDisabled, navigationBusy, busyActions, onAsk,
  askTargets = [], askTargetId = null, answer, trailCollapsed, trailWidth, trailMaxWidth, onToggleTrail, onTrailWidthChange,
  onTrailWidthCommit, searchURLPrefix,
}: BrowserChromeProps): ReactElement {
  const [modeOverride, setModeOverride] = useState<BrowserIntent | null>(null);
  const [editing, setEditing] = useState(false);
  const [highlightedSuggestionId, setHighlightedSuggestionId] = useState<string | null>(null);
  const [notice, setNotice] = useState('');
  const panels = useBrowserPanels();
  const downloadsOpen = panels.open === 'downloads';
  const bookmarksOpen = panels.open === 'bookmarks';
  const siteRulesOpen = panels.open === 'site_rules';
  const [findOpen, setFindOpen] = useState(false);
  const [findFocus, setFindFocus] = useState(0);
  const [tabMenu, setTabMenu] = useState<{ readonly x: number; readonly y: number; readonly tabId: string } | null>(null);
  const listboxId = useId();
  const sendRef = useRef<HTMLButtonElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const retryFocus = useRef(false);
  const popupRef = useRef<HTMLDivElement>(null);
  const toolbarRef = useRef<HTMLFormElement>(null);
  const inputDisabled = !state.attached || state.target_id === null || state.generation === null;
  // The host reads the star from the whole bookmarks store; state.bookmarks holds only the newest ones.
  const bookmarked = state.tabs.find((tab) => tab.id === state.active_tab_id)?.bookmarked === true;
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
  const addressLike = !/^[@/>]/.test(typed) && addressURL(typed) !== null;
  const inferredMode: BrowserIntent = addressLike ? 'page' : typed.startsWith('>') ? 'command' : typed.startsWith('@') ? 'ask'
    : defaultAskTarget !== undefined && /^(why|what|how|when|where|who|explain|summari[sz]e|compare|can|should)\b|\?$/.test(typed.toLowerCase()) ? 'ask' : 'page';
  const mode = typed.startsWith('>') ? 'command' : typed.startsWith('@') ? 'ask' : typed.startsWith('/') ? 'page' : modeOverride ?? inferredMode;
  const answerResting = answerSelected && !editing;
  const answerFieldValue = answerResting ? answer.prompt || answer.observedURL : draft;
  const markEditing = (value: boolean): void => { setEditing(value); if (!value) setModeOverride(null); onEditingChange?.(value); };
  usePageActivated(() => { if (editing) { markEditing(false); inputRef.current?.blur(); } }); // the page took the keyboard: the field and its list let go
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
    // Back on an answer returns to the page it was asked about: the answer is the only thing that leaves.
    if (action === 'back' && answerSelected) { clearSelectedAnswer(); return; }
    // A new tab acts on no tab: it goes to the host, which creates it or says why not.
    const human = state.input_owner.state === 'human', targeted = state.target_id !== null && state.generation !== null;
    const recoverTab = action === 'switch_tab' && state.close == null && human && targeted && state.tabs.some((tab) => tab.id === options?.tab_id);
    if (navigationDisabled && !(((action === 'new_tab' || action === 'new_secure_tab') && human && targeted) || recoverTab)) {
      setNotice(!human ? INPUT_LOCKED : `Browser is not attached${state.reason ? `: ${state.reason}` : ''}.`);
      return;
    }
    clearSelectedAnswer(); onAction(action, url, options);
    if (action === 'navigate') releaseToPage();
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
    if (command === 'new secure tab' || command === 'open new secure tab') { dispatchNavigation('new_secure_tab', 'about:blank'); return true; }
    if (command === 'reopen closed tab') { dispatchNavigation('reopen_closed_tab'); return true; }
    if (command === 'pin current tab' || command === 'unpin current tab') { const tab = state.tabs.find((candidate) => candidate.id === state.active_tab_id); if (tab) { onAction('set_tab_pinned', undefined, { tab_id: tab.id, pinned: command === 'pin current tab' }); return true; } }
    return false;
  };
  const matchingTargets = askTargets.filter((target) => {
    const address = explicitAgent.toLowerCase();
    const id = target.agentId.toLowerCase(); const label = target.label.toLowerCase();
    return address === id || address.startsWith(id + ' ') || address === label || address.startsWith(label + ' ');
  });
  const suggestions = useMemo(() => buildSuggestions({ typed, mode, state, askEnabled: onAsk !== undefined, askTargets, matchingTargets, defaultAskTarget, observedURL, addressLike, searchURLPrefix, explicitCommand, explicitSearch, nativeLoading }),
    [addressLike, askTargets, defaultAskTarget, explicitCommand, explicitSearch, matchingTargets, mode, nativeLoading, onAsk, observedURL, searchURLPrefix, state, typed]);
  const recommendedKind = typed.startsWith('>') || mode === 'command' ? 'command' : typed.startsWith('@') || (mode === 'ask' && defaultAskTarget) ? 'ask' : addressLike ? 'navigate' : 'search';
  const recommendedIndex = suggestions.findIndex((suggestion) => !suggestion.disabled && suggestion.kind === recommendedKind && (suggestion.kind !== 'ask' || typed.startsWith('@') || suggestion.value === defaultAskTarget?.conversationId));
  const highlightedIndex = suggestions.findIndex((suggestion) => !suggestion.disabled && suggestion.id === highlightedSuggestionId);
  const suggestionIndex = highlightedIndex >= 0 ? highlightedIndex : recommendedIndex >= 0 ? recommendedIndex : suggestions.findIndex((suggestion) => !suggestion.disabled);
  const selectedSuggestion = suggestionIndex >= 0 ? suggestions[suggestionIndex] : undefined;
  const selectedTarget = selectedSuggestion?.kind === 'ask' ? askTargets.find((target) => target.conversationId === selectedSuggestion.value) : undefined;
  const toolbarLabel = answerResting ? 'Answer' : selectedSuggestion?.kind === 'ask' ? (selectedTarget ? 'Ask ' + selectedTarget.label : 'Ask') : intentLabel(mode);
  const hint = barHint({ editing, agentLabel: selectedTarget?.label, url: state.url, answerCreatedAt: answerSelected ? answer?.createdAt : undefined });
  const historyNotice = Boolean(state.history_status?.read_error || state.history_status?.write_error || state.history_status?.truncated || state.history_status?.loading || state.history_error || busyActions.has('retry_history'));
  const suggestionOpen = editing && ((typed !== '' || mode === 'command') && suggestions.length > 0 || historyNotice);
  useEffect(() => {
    if (!retryFocus.current || busyActions.has('retry_history')) return;
    retryFocus.current = false;
    if (document.activeElement === document.body || document.activeElement?.closest('.browser-one-field__retry')) inputRef.current?.focus();
  }, [busyActions, state.history_status?.revision]);
  useBrowserShortcutFocus(state, draft, inputRef, onDraftChange, markEditing);
  useBrowserChromeKeys({ state, answer, answerSelected, navigationDisabled, inputRef, onAction, onDraftChange, beginInputEditing, markEditing });
  const panelHandlers = { openFind: () => { setFindOpen(true); setFindFocus((n) => n + 1); }, openDownloads: () => panels.show('downloads'), openBookmarks: () => panels.show('bookmarks'), showHistory: () => { if (trailCollapsed) onToggleTrail(); } };
  useBrowserShortcuts({ state, navigationDisabled, onAction, ...panelHandlers });
  useBrowserShortcutReceipts(state, panelHandlers);
  const closeFind = (): void => { setFindOpen(false); onAction('stop_find'); };
  useEffect(() => { setFindOpen(false); setTabMenu(null); setModeOverride(null); panels.hide('extensions'); }, [state.active_tab_id, state.observation?.document_revision]);
  const moveSuggestion = (direction: 1 | -1): void => {
    const enabled = suggestions.map((suggestion, index) => suggestion.disabled ? -1 : index).filter((index) => index >= 0);
    if (enabled.length === 0) return;
    const position = enabled.indexOf(suggestionIndex);
    const next = enabled[(position + direction + enabled.length) % enabled.length];
    setHighlightedSuggestionId(suggestions[next].id);
  };
  // Like a browser, a submitted address leaves the address bar and its Send button: DOM focus is released here and
  // the host moves keyboard focus to the page view once the navigation is issued.
  const releaseToPage = (): void => {
    const held = document.activeElement;
    if (held instanceof HTMLElement && toolbarRef.current?.contains(held)) held.blur();
  };
  const activate = (suggestion: BrowserOneFieldSuggestion): void => {
    if (suggestion.disabled) { setNotice(suggestion.detail); return; }
    if (navigationDisabled) { setNotice(INPUT_LOCKED); return; }
    markEditing(false); setHighlightedSuggestionId(null); releaseToPage();
    if (suggestion.kind === 'command') { if (!runCommand(suggestion.value ?? '')) setNotice('That browser command is unavailable.'); return; }
    if (suggestion.kind === 'tab' && suggestion.tabId) { dispatchNavigation('switch_tab', undefined, { tab_id: suggestion.tabId }); return; }
    if (suggestion.kind === 'ask' && onAsk && observedURL) { const target = askTargets.find((candidate) => candidate.conversationId === suggestion.value); if (target) onAsk(promptFor(typed, target), observedURL, target.conversationId); return; }
    if (suggestion.kind === 'search') { const url = searchURL(suggestion.value ?? '', searchURLPrefix); if (url) dispatchNavigation('navigate', url); return; }
    if (suggestion.kind === 'navigate' || suggestion.kind === 'history' || suggestion.kind === 'bookmark') { dispatchNavigation('navigate', suggestion.value); return; }
    setNotice('There is no agent to ask.');
  };
  const submit = (event: FormEvent<HTMLFormElement>): void => { runSubmit(event); reportFocusAfterSubmit(mode); };
  const runSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (answerResting) { beginInputEditing(); return; }
    if (navigationDisabled) { setNotice(INPUT_LOCKED); return; }
    const selected = selectedSuggestion;
    if (selected) { activate(selected); return; }
    if (mode === 'ask' && typed !== '') { const target = typed.startsWith('@') ? (matchingTargets.length === 1 ? matchingTargets[0] : undefined) : defaultAskTarget; if (target && onAsk && observedURL) onAsk(promptFor(typed, target), observedURL, target.conversationId); else setNotice('Open a page and choose one agent with @ before asking.'); markEditing(false); return; }
    if (mode === 'command' || typed.startsWith('>')) { if (!runCommand(explicitCommand)) setNotice('That browser command is unavailable.'); markEditing(false); return; }
    if (typed !== '') { const url = typed.startsWith('/') ? searchURL(explicitSearch, searchURLPrefix) : navigateURL(typed, searchURLPrefix); if (url) dispatchNavigation('navigate', url); markEditing(false); return; }
    onSubmit(event); markEditing(false);
  };
  const followUp = (): void => {
    onDraftChange(''); setModeOverride('ask'); setHighlightedSuggestionId(null); setNotice('');
    markEditing(true); inputRef.current?.focus();
  };
  const cycleIntent = (reverse: boolean): void => {
    setModeOverride(nextIntent(mode, reverse)); setHighlightedSuggestionId(null); markEditing(true);
  };
  const onChatbarKeyDown = (event: ReactKeyboardEvent<HTMLInputElement>): void => {
    if (inputMethodOwnsKey(event, 'address_bar', 'browser')) return; // an input method's Enter picks no suggestion; its Esc keeps the draft
    if (event.key === 'Escape') {
      event.preventDefault();
      if (suggestionOpen) { markEditing(false); return; }
      onDraftChange(state.url ?? ''); setHighlightedSuggestionId(null); markEditing(false); event.currentTarget.blur();
      return;
    }
    // The intent button shows a Tab key cap, so Tab does exactly that: it changes the intent and the
    // caret stays in the field (project lead, 2026-11-10: it moved focus away instead). Shift+Tab and Escape
    // leave the field, so the keyboard is never trapped here.
    if (event.key === 'Tab' && !event.shiftKey) {
      event.preventDefault(); cycleIntent(false);
      return;
    }
    if (event.key === 'ArrowDown' && suggestionOpen) { event.preventDefault(); moveSuggestion(1); return; }
    if (event.key === 'ArrowUp' && suggestionOpen) { event.preventDefault(); moveSuggestion(-1); return; }
    if (event.key === 'Enter' && suggestionOpen) {
      event.preventDefault();
      if (selectedSuggestion) { activate(selectedSuggestion); reportFocusAfterSubmit(`suggestion:${selectedSuggestion.kind}`); }
      else if (typed.startsWith('@')) setNotice('Choose one agent with @ before asking.');
    }
  };
  const activeSecure = state.tabs.find((tab) => tab.id === state.active_tab_id)?.secure === true;
  const tabItems = buildTabItems(state, answer, onAction, (anchor, tabId) => setTabMenu({ ...anchor, tabId }));
  const activeTabId = answerSelected && answer?.activeAnswerId ? `answer:${answer.activeAnswerId}` : `page:${state.active_tab_id}`;
  return <>
        <div className="browser-chrome">
        <BrowserTrail state={state} answer={answer} onAction={onAction} navigationDisabled={navigationDisabled} collapsed={trailCollapsed} width={trailWidth} maxWidth={trailMaxWidth} onToggle={onToggleTrail} onWidthChange={onTrailWidthChange} onWidthCommit={onTrailWidthCommit} />
        <div className="browser-chrome__main">
        <div
          className="browser-chrome__tabs">{trailCollapsed && <button type="button" className="browser-chrome__history-toggle target-size" aria-label="Show browser history" aria-expanded={false} onClick={onToggleTrail}>Show history</button>}<Tabs
          tabs={tabItems}
          activeTabId={activeTabId}
          onActiveTabChange={(id) => { if (id.startsWith('answer:')) answer?.onSelectAnswer(id.slice(7)); else { dispatchNavigation('switch_tab', undefined, { tab_id: id.slice(5) }); } }} nativePageOverlay
          onReorder={(id, to) => { if (id.startsWith('page:') && to < state.tabs.length) dispatchNavigation('move_tab', undefined, { tab_id: id.slice(5), to_index: to }); }}
          ariaLabel="Browser tabs"
          className="browser-chrome__tab-primitive" />
        <span className="browser-chrome__tab-count gormlin-visually-hidden" aria-label={`${state.tabs.length} browser tabs`}>{state.tabs.length}</span>
        <BrowserNewTabButtons onNewTab={() => dispatchNavigation('new_tab', 'about:blank')} onNewSecureTab={() => dispatchNavigation('new_secure_tab', 'about:blank')} />
        </div>
        <form ref={toolbarRef} className="browser-chrome__toolbar" onSubmit={submit} onBlur={handleFocusBoundaryBlur} aria-label={`${toolbarLabel} browser input`}>
        <BrowserNavButtons state={state} answerSelected={answerSelected} disabled={navigationDisabled} busy={navigationBusy} busyActions={busyActions} nativeLoading={nativeLoading} lifecycle={lifecycle} onNavigate={dispatchNavigation} />
        <div className="browser-chrome__chatbar" data-editing={editing} data-intent={mode} data-secure={activeSecure ? 'true' : undefined}>
        <button type="button" className="browser-chrome__mode target-size" aria-label={`Current intent ${toolbarLabel}; click to cycle`} onClick={() => { beginInputEditing(); setModeOverride(nextIntent(mode)); setHighlightedSuggestionId(null); }}><span className="browser-chrome__mode-icon" aria-hidden="true">{mode === 'ask' && !answerResting ? <AnswerIcon /> : <ArrowRightIcon />}</span>{toolbarLabel}<kbd>Tab</kbd>
        </button>{activeSecure && <BrowserSecureBadge />}{!answerSelected && !activeSecure && isHTTPS(state.url) && <span className="browser-chrome__lock" aria-label="HTTPS page">
        <LockIcon />
        </span>}
        <input ref={inputRef} value={answerFieldValue}
          onChange={(event) => { beginInputEditing(); setHighlightedSuggestionId(null); setNotice(''); onDraftChange(event.target.value); }}
          onFocus={(event) => { beginInputEditing(); selectAddress(event.currentTarget); }}
          onClick={(event) => selectAddress(event.currentTarget)}
          onKeyDown={onChatbarKeyDown} data-browser-chatbar-input="true"
          role="combobox"
          aria-label={toolbarLabel}
          aria-autocomplete="list"
          aria-expanded={suggestionOpen}
          aria-controls={suggestionOpen ? listboxId : undefined}
          aria-activedescendant={suggestionOpen && suggestionIndex >= 0 ? `${listboxId}-${suggestionIndex}` : undefined}
          placeholder={mode === 'ask' ? 'Ask about this page' : mode === 'command' ? 'Type a browser command' : (state.url ?? 'Search or enter URL')}
          spellCheck={false}
          disabled={inputDisabled} />
        <BrowserZoomBadge tabId={state.active_tab_id} percent={state.tabs.find((tab) => tab.id === state.active_tab_id)?.zoom_percent ?? 100} onReset={() => onAction('page_zoom_reset')} />
        {hint !== '' && <span className="browser-chrome__hint">{hint}</span>}
        <button ref={sendRef} type="submit" className="browser-chrome__send target-size" aria-label={toolbarLabel} disabled={answerResting || navigationDisabled || navigationBusy || typed === ''}>
        <SendIcon />
        </button>
        </div>
        <button
          type="button"
          className="browser-chrome__icon-button target-size"
          aria-label={bookmarked ? 'Remove bookmark' : 'Bookmark current page'}
          aria-pressed={bookmarked}
          disabled={navigationDisabled || state.url === undefined || state.url === 'about:blank'}
          onClick={() => (bookmarked ? onAction('bookmark_remove', state.url) : onAction('bookmark_add'))}>
        <BookmarkIcon filled={bookmarked} />
        </button>
        <WebMCPSiteTools open={panels.open === 'site_tools'} onOpenChange={(next) => (next ? panels.show('site_tools') : panels.hide('site_tools'))} />
        <BrowserDownloads downloads={state.downloads ?? []} open={downloadsOpen} disabled={navigationDisabled} onOpenChange={(next) => (next ? panels.show('downloads') : panels.hide('downloads'))} onAction={onAction} />
        <BrowserExtensions open={panels.open === 'extensions'} onOpenChange={(next) => (next ? panels.show('extensions') : panels.hide('extensions'))} />
        <BrowserCommandMenu state={state} nativeLoading={nativeLoading} onBookmarks={() => panels.show('bookmarks')} onSitePermissions={() => panels.show('site_rules')} onNavigate={dispatchNavigation} onAction={onAction} />
        </form>
        <BrowserPersistenceStatus state={state} activeSecure={activeSecure} busyActions={busyActions} onAction={onAction} />
        {suggestionOpen && <div ref={popupRef} className="browser-one-field__popup" data-browser-overlay="suggestions" data-browser-overlay-rect="suggestions" onBlur={handleFocusBoundaryBlur}>
        <BrowserOneFieldSuggestions
          id={listboxId}
          suggestions={suggestions}
          activeIndex={suggestionIndex}
          historyStatus={state.history_status}
          historyError={state.history_error}
          historyBusy={busyActions.has('retry_history')}
          onRetryHistory={() => { retryFocus.current = true; onAction('retry_history'); }}
          onActivate={activate} />
        </div>}{notice !== '' && <div className="browser-chrome__mode-notice" role="status">{notice}</div>}
        <BrowserPageAccess prompts={state.page_permissions ?? []} popups={state.popups ?? []} rules={state.page_permission_rules ?? []} rulesOpen={siteRulesOpen} onRulesClose={() => panels.hide('site_rules')} activeTabId={state.active_tab_id} disabled={navigationDisabled} dismissDisabled={dismissDisabled} onAction={onAction} />
        {bookmarksOpen && <BrowserBookmarks bookmarks={state.bookmarks} disabled={navigationDisabled} onClose={() => panels.hide('bookmarks')} onAction={(action, url, options) => (action === 'navigate' ? dispatchNavigation(action, url, options) : onAction(action, url, options))} />}
        {findOpen && <BrowserFindBar find={state.find ?? null} focusRequest={findFocus} disabled={navigationDisabled} onAction={onAction} onClose={closeFind} />}
        {tabMenu !== null && state.tabs.some((tab) => tab.id === tabMenu.tabId) && <BrowserTabMenu anchor={tabMenu} tab={state.tabs.find((tab) => tab.id === tabMenu.tabId)!} openTabs={state.tabs.length} disabled={navigationDisabled} onAction={onAction} onClose={() => setTabMenu(null)} />}
      </div></div>
    {answerSelected && answer && <BrowserAnswerPage answer={answer} progress={state.source_progress?.operation_id === answer.operationId ? state.source_progress : null} onOpenLink={(url) => dispatchNavigation('new_tab', url)} onFollowUp={followUp} followUpDisabled={navigationDisabled || onAsk === undefined || activeTarget === undefined} />}
  </>;
}

export default BrowserChrome;
