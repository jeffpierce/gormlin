import type { ReactElement } from 'react';
import type { BrowserHistoryStatus } from './browserClient';
import { stateFor } from '../state-vocab';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { historyFailureText } from './browserHistoryState';

export type BrowserIntent = 'page' | 'ask' | 'command';
export type BrowserSuggestionGroup = 'ASK' | 'NAVIGATE' | 'SEARCH' | 'COMMAND';
export type BrowserSuggestionKind = 'ask' | 'history' | 'bookmark' | 'tab' | 'navigate' | 'search' | 'command' | 'unavailable';

export interface BrowserOneFieldSuggestion {
  readonly id: string;
  readonly label: string;
  readonly detail: string;
  readonly group: BrowserSuggestionGroup;
  readonly kind: BrowserSuggestionKind;
  readonly value?: string;
  readonly tabId?: string;
  readonly disabled?: boolean;
  /** An ask row that sends the typed question to the agent without the page. */
  readonly pageless?: boolean;
}

export function intentLabel(intent: BrowserIntent): string {
  return intent === 'ask' ? 'Ask' : 'Page';
}

export function nextIntent(intent: BrowserIntent, backwards = false): BrowserIntent {
  const order: readonly BrowserIntent[] = ['page', 'ask'];
  const index = order.indexOf(intent);
  return order[(index + (backwards ? order.length - 1 : 1)) % order.length];
}

export function searchURL(value: string, prefix: string | null): string | null {
	return prefix ? `${prefix}${encodeURIComponent(value.trim())}` : null;
}

/** Schemes an address names without "//"; any scheme written with "//" is an address too, except javascript:. */
const ADDRESS_SCHEME = /^(?:https?|file|data|about|gormlin|chrome|chrome-extension|view-source|mailto|tel):/i;
const SLASHED_SCHEME = /^[a-z][a-z0-9+.-]*:\/\//i;
const ANY_SCHEME = /^[a-z][a-z0-9+.-]*:/i;
/** localhost and IP literals, with an optional port: local servers, opened over http as other browsers do. */
const LOCAL_HOST = /^(?:localhost|\d{1,3}(?:\.\d{1,3}){3}|\[[0-9a-f:.]+\])(?::\d{1,5})?(?:[/?#]|$)/i;
const HOST_PORT = /^[a-z0-9-]+(?:\.[a-z0-9-]+)*:\d{1,5}(?:[/?#]|$)/i;

/**
 * The URL a typed value names, or null when it is a search: an explicit URL as
 * typed (spaces included, as in a data: URL), localhost or an IP literal over
 * http, and a dotted host or host:port over https. Any other text with spaces,
 * an unknown scheme without "//", or a user name before the host (a@b.com) is
 * a search.
 */
export function addressURL(value: string): string | null {
  const typed = value.trim();
  if (typed === '' || /^javascript:/i.test(typed)) return null;
  if (ADDRESS_SCHEME.test(typed) || SLASHED_SCHEME.test(typed)) return typed;
  if (/\s/.test(typed)) return null;
  if (LOCAL_HOST.test(typed)) return `http://${typed}`;
  if (HOST_PORT.test(typed)) return `https://${typed}`;
  if (ANY_SCHEME.test(typed)) return null;
  const host = typed.split(/[/?#]/, 1)[0] ?? '';
  return host.includes('.') && !host.includes('@') ? `https://${typed}` : null;
}

export function navigateURL(value: string, prefix: string | null): string | null {
  return addressURL(value) ?? searchURL(value.trim(), prefix);
}

function SuggestionIcon({ kind }: { readonly kind: BrowserSuggestionKind }): ReactElement {
  if (kind === 'bookmark') return <span className="browser-one-field__icon" aria-hidden="true"><svg viewBox="0 0 16 16"><path d="M8 1.8 9.9 5.65l4.25.62-3.08 3 .73 4.23L8 11.5l-3.8 2 .73-4.23-3.08-3 4.25-.62L8 1.8Z" /></svg></span>;
  if (kind === 'history') return <span className="browser-one-field__icon" aria-hidden="true"><svg viewBox="0 0 16 16"><path d="M3 7a5 5 0 1 1 1.5 3.5M3 3v4h4M8 4.5V8l2.2 1.3" /></svg></span>;
  if (kind === 'tab') return <span className="browser-one-field__icon" aria-hidden="true"><svg viewBox="0 0 16 16"><circle cx="8" cy="8" r="5.5" /><path d="M2.5 8h11M8 2.5c1.8 2 1.8 9 0 11" /></svg></span>;
  if (kind === 'command') return <span className="browser-one-field__icon" aria-hidden="true"><svg viewBox="0 0 16 16"><path d="m3 4 4 4-4 4M9 12h4" /></svg></span>;
  if (kind === 'ask') return <span className="browser-one-field__icon" aria-hidden="true"><svg viewBox="0 0 16 16"><path d="M3 3.5h8.5A1.5 1.5 0 0 1 13 5v4.5A1.5 1.5 0 0 1 11.5 11H7l-2.6 2v-2H3A1.5 1.5 0 0 1 1.5 9.5V5A1.5 1.5 0 0 1 3 3.5Z" /></svg></span>;
  if (kind === 'search') return <span className="browser-one-field__icon" aria-hidden="true"><svg viewBox="0 0 16 16"><circle cx="7" cy="7" r="4.5" /><path d="m10.5 10.5 3 3" /></svg></span>;
  if (kind === 'navigate') return <span className="browser-one-field__icon" aria-hidden="true"><svg viewBox="0 0 16 16"><path d="M3 8h9M8 4l4 4-4 4" /></svg></span>;
  return <span className="browser-one-field__icon browser-one-field__icon--unavailable" aria-hidden="true"><svg viewBox="0 0 16 16"><path d="M8 2 14 13H2L8 2ZM8 6v3M8 11v.4" /></svg></span>;
}
function HistoryWarningIcon(): ReactElement {
  return <span className="browser-one-field__history-warning" aria-hidden="true"><svg viewBox="0 0 14 14"><path d="M7 2L13 12H1L7 2z" /><path d="M7 6v3M7 10.5v.5" /></svg></span>;
}

export function BrowserOneFieldSuggestions({
  id, suggestions, activeIndex, historyStatus, historyError = '', historyBusy = false, onRetryHistory, onActivate,
}: {
  readonly id: string;
  readonly suggestions: readonly BrowserOneFieldSuggestion[];
  readonly activeIndex: number;
  readonly historyStatus?: BrowserHistoryStatus | null;
  readonly historyError?: string;
  readonly historyBusy?: boolean;
  readonly onRetryHistory?: () => void;
  readonly onActivate: (suggestion: BrowserOneFieldSuggestion) => void;
}): ReactElement {
  let previousGroup: BrowserSuggestionGroup | null = null;
  const readFailed = historyStatus?.read_error === 'history_read_failed';
  const writeFailed = historyStatus?.write_error === 'history_write_failed';
  const waiting = historyBusy || historyStatus?.loading === true;
  const retryable = waiting || readFailed || writeFailed || historyError !== '';
  const statusMessage = waiting ? 'Loading history…' : historyFailureText(historyStatus ?? null, historyError);
  return <>
    <div id={id} className="browser-one-field__suggestions" role="listbox" aria-label="Browser suggestions">
    {suggestions.map((suggestion, index) => {
      const heading = suggestion.group !== previousGroup;
      previousGroup = suggestion.group;
      return <div className="browser-one-field__group" data-group={suggestion.group} key={suggestion.id}>
        {heading && <div className="browser-one-field__group-heading"><span>{suggestion.group}</span><span aria-hidden="true" />{suggestion.group !== 'NAVIGATE' && <kbd aria-label={`${suggestion.group.toLowerCase()} shortcut`}>{suggestion.group === 'ASK' ? '@' : suggestion.group === 'SEARCH' ? '/' : '>'}</kbd>}</div>}
        <button id={`${id}-${index}`} type="button" role="option" aria-selected={index === activeIndex} aria-disabled={suggestion.disabled || undefined} disabled={suggestion.disabled}
          className={index === activeIndex ? 'browser-one-field__suggestion browser-one-field__suggestion--active' : 'browser-one-field__suggestion'}
          onMouseDown={(event) => event.preventDefault()} onClick={() => !suggestion.disabled && onActivate(suggestion)}>
          <SuggestionIcon kind={suggestion.kind} /><span className="browser-one-field__suggestion-copy"><strong>{suggestion.label}</strong><small>{suggestion.detail}</small></span>
          {suggestion.kind === 'unavailable' && <span className="browser-one-field__tag">Unavailable</span>}
          {(suggestion.kind === 'bookmark' || suggestion.kind === 'history') && <span className="browser-one-field__tag" data-kind={suggestion.kind}>{suggestion.kind === 'bookmark' ? 'bookmark' : 'history'}</span>}
          {index === activeIndex && !suggestion.disabled && <kbd>Enter</kbd>}
        </button>
      </div>;
    })}
    </div>
    {retryable && <div className="browser-one-field__history-footer" role="status" aria-live="polite">
      {waiting ? <StatusIndicator state={stateFor('pending')} showWord={false} /> : <HistoryWarningIcon />}
      <span>{statusMessage}</span>
      {onRetryHistory && <button type="button" className="browser-one-field__retry target-size" disabled={waiting} onClick={onRetryHistory}>Retry</button>}
    </div>}
  </>;
}
