import { addressURL, intentLabel, type BrowserIntent, type BrowserOneFieldSuggestion } from './BrowserOneField';
import type { BrowserViewState } from './browserControl';
import type { BrowserAskTarget } from './useBrowserAnswer';
import { buildSuggestions } from './browserChromeSuggestions';

export interface OneFieldVerdictInput {
  readonly draft: string; readonly modeOverride: BrowserIntent | null; readonly state: BrowserViewState;
  readonly askTargets: readonly BrowserAskTarget[]; readonly askTargetId: string | null; readonly askEnabled: boolean;
  /** The selected answer's conversation and page, or null when a page is shown. */
  readonly answer: { readonly conversationId: string; readonly observedURL: string } | null;
  readonly searchURLPrefix: string | null; readonly nativeLoading: boolean; readonly highlightedSuggestionId: string | null;
  /** The standing agent that wrote the diff under review, when one is under review. */
  readonly reviewAuthorAgentId?: string;
}

const QUESTION = /^(why|what|how|when|where|who|explain|summari[sz]e|compare|can|should)\b|\?$/;

/**
 * What the one field will do with what is typed: the verdict (page, ask or command), the suggestion rows, and the
 * row Enter takes. Sigils force the verdict ('@' ask, '/' search, '>' command); otherwise an address is a page, a
 * question with one agent to ask is an ask, and the chip or Tab can override it.
 */
export function oneFieldVerdict(input: OneFieldVerdictInput) {
  const { state, askTargets, answer } = input;
  const typed = input.draft.trim();
  const explicitCommand = typed.startsWith('>') ? typed.slice(1).trim() : typed;
  const explicitSearch = typed.startsWith('/') ? typed.slice(1).trim() : '';
  const explicitAgent = typed.startsWith('@') ? typed.slice(1).trim().toLowerCase() : '';
  const tab = state.tabs.find((candidate) => candidate.id === state.active_tab_id);
  const observedURL = tab?.private && !tab.agent_readable ? undefined : answer !== null ? answer.observedURL : state.url;
  const activeTarget = askTargets.find((target) => target.conversationId === (answer !== null ? answer.conversationId : input.askTargetId));
  const defaultAskTarget = activeTarget ?? (answer === null && askTargets.length === 1 ? askTargets[0] : undefined);
  const addressLike = !/^[@/>]/.test(typed) && addressURL(typed) !== null;
  const inferredMode: BrowserIntent = addressLike ? 'page' : typed.startsWith('>') ? 'command' : typed.startsWith('@') ? 'ask'
    : defaultAskTarget !== undefined && QUESTION.test(typed.toLowerCase()) ? 'ask' : 'page';
  const mode: BrowserIntent = typed.startsWith('>') ? 'command' : typed.startsWith('@') ? 'ask' : typed.startsWith('/') ? 'page' : input.modeOverride ?? inferredMode;
  const matchingTargets = askTargets.filter((target) => {
    const id = target.agentId.toLowerCase(); const label = target.label.toLowerCase();
    return explicitAgent === id || explicitAgent.startsWith(id + ' ') || explicitAgent === label || explicitAgent.startsWith(label + ' ');
  });
  const reviewAuthor = input.reviewAuthorAgentId ? askTargets.find((target) => target.agentId === input.reviewAuthorAgentId) : undefined;
  const suggestions: readonly BrowserOneFieldSuggestion[] = buildSuggestions({ typed, mode, state, askEnabled: input.askEnabled, askTargets, reviewAuthor, matchingTargets,
    defaultAskTarget, observedURL, addressLike, searchURLPrefix: input.searchURLPrefix, explicitCommand, explicitSearch, nativeLoading: input.nativeLoading });
  const recommendedKind = typed.startsWith('>') || mode === 'command' ? 'command' : typed.startsWith('@') || (mode === 'ask' && defaultAskTarget) ? 'ask' : addressLike ? 'navigate' : 'search';
  const recommendedIndex = suggestions.findIndex((suggestion) => !suggestion.disabled && suggestion.kind === recommendedKind
    && (suggestion.kind !== 'ask' || typed.startsWith('@') || suggestion.value === defaultAskTarget?.conversationId));
  const highlightedIndex = suggestions.findIndex((suggestion) => !suggestion.disabled && suggestion.id === input.highlightedSuggestionId);
  const suggestionIndex = highlightedIndex >= 0 ? highlightedIndex : recommendedIndex >= 0 ? recommendedIndex : suggestions.findIndex((suggestion) => !suggestion.disabled);
  const selectedSuggestion = suggestionIndex >= 0 ? suggestions[suggestionIndex] : undefined;
  const selectedTarget = selectedSuggestion?.kind === 'ask' ? askTargets.find((target) => target.conversationId === selectedSuggestion.value) : undefined;
  const verdictLabel = selectedSuggestion?.kind === 'ask' ? (selectedTarget ? 'Ask ' + selectedTarget.label : 'Ask') : intentLabel(mode);
  return { typed, explicitCommand, explicitSearch, observedURL, activeTarget, defaultAskTarget, mode, matchingTargets,
    suggestions, suggestionIndex, selectedSuggestion, selectedTarget, verdictLabel };
}
