import { navigateURL, type BrowserIntent, type BrowserOneFieldSuggestion } from './BrowserOneField';
import type { BrowserViewState } from './browserControl';
import type { BrowserAskTarget } from './useBrowserAnswer';
import { chordText } from './browserChord';
import { askablePage } from './browserAskText';
import { questionFor } from './browserChromePrompt';

export interface SuggestionInput {
  readonly typed: string; readonly mode: BrowserIntent; readonly state: BrowserViewState;
  readonly askEnabled: boolean; readonly askTargets: readonly BrowserAskTarget[];
  /** The open conversation with the agent that wrote the diff under review, when there is one. */
  readonly reviewAuthor?: BrowserAskTarget;
  readonly matchingTargets: readonly BrowserAskTarget[]; readonly defaultAskTarget: BrowserAskTarget | undefined;
  readonly observedURL: string | undefined; readonly addressLike: boolean; readonly searchURLPrefix: string | null;
  readonly explicitCommand: string; readonly explicitSearch: string; readonly nativeLoading: boolean;
}

/** The one-field suggestion rows for what is typed: ask, navigate, search, then commands. */
export function buildSuggestions(input: SuggestionInput): readonly BrowserOneFieldSuggestion[] {
  const { typed, mode, state, askTargets, matchingTargets, defaultAskTarget, observedURL, addressLike, searchURLPrefix,
    explicitCommand, explicitSearch, nativeLoading } = input;
    const rows: BrowserOneFieldSuggestion[] = [];
    const forcedAsk = typed.startsWith('@');
    const forcedSearch = typed.startsWith('/');
    const forcedCommand = typed.startsWith('>') || (mode === 'command' && !forcedAsk && !forcedSearch);
    if (!forcedSearch && !forcedCommand && input.askEnabled) {
      const targets = forcedAsk ? matchingTargets : [...(defaultAskTarget ? [defaultAskTarget] : []), ...askTargets.filter((target) => target.conversationId !== defaultAskTarget?.conversationId)];
      const page = askablePage(observedURL);
      const shown = targets.length > 0 && (!forcedAsk || targets.length === 1) ? targets.slice(0, 3) : [];
      // With a page open, asking about it comes first and the first agent can also take the question without the page;
      // with no page, each agent takes the question alone.
      if (page !== '') rows.push(...shown.map((target) => ({ id: `ask:${target.conversationId}`, label: `Ask ${target.label} about this page`, detail: page,
        group: 'ASK' as const, kind: 'ask' as const, value: target.conversationId })));
      rows.push(...(page !== '' ? shown.slice(0, 1) : shown).filter((target) => questionFor(typed, target) !== '').map((target) => ({ id: `ask-only:${target.conversationId}`, label: `Ask ${target.label}`,
        detail: questionFor(typed, target), group: 'ASK' as const, kind: 'ask' as const, value: target.conversationId, pageless: true })));
      const author = input.reviewAuthor;
      if (author && !forcedAsk && !rows.some((row) => row.value === author.conversationId) && questionFor(typed, author) !== '') rows.push({ id: `ask-author:${author.conversationId}`,
        label: `Ask ${author.label}`, detail: 'wrote the diff you are reviewing', group: 'ASK', kind: 'ask', value: author.conversationId, pageless: true });
      if (rows.length === 0 && (forcedAsk || mode === 'ask')) rows.push({ id: 'ask:unavailable',
        ...(targets.length > 1 ? { label: 'More than one agent matches', detail: 'Type more of the name after @.' }
          : shown.length > 0 ? { label: 'Type a question', detail: 'There is no page here to ask about.' }
            : { label: 'No agent matches that name', detail: 'Type @ and an agent or conversation name.' }),
        group: 'ASK', kind: 'unavailable', disabled: true });
    }
    if (forcedAsk) return rows;
    const needle = forcedSearch ? explicitSearch : typed;
    if (!forcedSearch && !forcedCommand) {
      const nav = [...state.tabs.map((tab) => ({ id: `tab:${tab.id}`, label: tab.title || 'New tab', detail: tab.url,
        group: 'NAVIGATE' as const, kind: 'tab' as const, value: tab.url, tabId: tab.id })),
      ...state.bookmarks.map((entry) => ({ id: `bookmark:${entry.id}`, label: entry.title || entry.url, detail: entry.url,
        group: 'NAVIGATE' as const, kind: 'bookmark' as const, value: entry.url })),
      ...state.history.map((entry) => ({ id: `history:${entry.id}`, label: entry.title || entry.url, detail: entry.url,
        group: 'NAVIGATE' as const, kind: 'history' as const, value: entry.url }))];
      if (addressLike) { const target = navigateURL(typed, searchURLPrefix); if (target) rows.push({ id: `navigate:${typed}`, label: 'Navigate to entered address', detail: typed,
        group: 'NAVIGATE', kind: 'navigate', value: target }); }
      rows.push(...nav.filter((row) => `${row.label} ${row.detail}`.toLowerCase().includes(needle.toLowerCase())).slice(0, 5));
    }
    if (!forcedCommand && needle !== '' && searchURLPrefix) {
      let engine = 'configured engine';
      try { engine = new URL(searchURLPrefix).hostname; } catch { /* Config validation reports malformed prefixes at save time. */ }
      rows.push({ id: `search:${needle}`, label: `Search ${engine} for “${needle}”`, detail: 'Web search', group: 'SEARCH', kind: 'search', value: needle });
    }
    if (forcedSearch) return rows;
    // [label, typed command, second line]: the second line is the command's shortcut, or what it does when it has none.
    const commands: [string, string, string][] = nativeLoading ? [['Stop loading', 'stop loading', 'Stops loading this page']] : [['Reload page', 'reload page', chordText('R')]];
    commands.push(['Go home', 'go home', 'Opens your home page'], ['Open new tab', 'open new tab', chordText('T')], ['New secure tab', 'new secure tab', chordText('Shift+N')], ['Reopen closed tab', 'reopen closed tab', chordText('Shift+T')]);
    const pinned = state.tabs.find((tab) => tab.id === state.active_tab_id)?.pinned === true;
    const query = (forcedCommand ? explicitCommand : typed).trim().toLowerCase();
    const queryVerb = query.split(/\s+/, 1)[0];
    if (state.active_tab_id && (queryVerb === 'pin' || queryVerb === 'unpin')) {
      commands.push(['Pin this tab', 'pin current tab', ''], ['Unpin this tab', 'unpin current tab', '']);
    } else if (state.active_tab_id) {
      commands.push(pinned ? ['Unpin this tab', 'unpin current tab', ''] : ['Pin this tab', 'pin current tab', '']);
    }
    rows.push(...commands.filter(([label, value]) => {
      const valueVerb = value.split(/\s+/, 1)[0];
      if ((queryVerb === 'pin' || queryVerb === 'unpin') && (valueVerb === 'pin' || valueVerb === 'unpin') && valueVerb !== queryVerb) return false;
      return forcedCommand ? explicitCommand === '' || `${label} ${value}`.toLowerCase().includes(explicitCommand.toLowerCase()) : `${label} ${value}`.toLowerCase().includes(typed.toLowerCase());
    }).map(([label, value, detail]) => ({ id: `command:${value}`, label, detail,
        group: 'COMMAND' as const, kind: 'command' as const, value })));
    return rows.slice(0, 12);
}
