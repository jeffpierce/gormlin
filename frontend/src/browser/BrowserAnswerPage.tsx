import { useEffect, useMemo, useState, type MouseEvent, type ReactElement } from 'react';
import type { BrowserAnswerState } from './useBrowserAnswer';
import type { BrowserSourceProgress } from './browserClient';
import { sourceProgressText } from './browserSourceProgress';
import { stateFor, type PresentationState } from '../state-vocab';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { browserAnswerSources } from './browserAnswerSources';
import { BrowserAnswerMarkdown } from './BrowserAnswerMarkdown';
import './BrowserAnswerPage.css';

export interface BrowserAnswerPageProps { readonly answer: BrowserAnswerState; readonly progress?: BrowserSourceProgress | null; readonly onFollowUp: () => void; readonly followUpDisabled: boolean; readonly onOpenLink?: (url: string) => void; }
function presentationState(value: string): PresentationState {
  const normalized = value.trim().toLowerCase();
  if (['running', 'streaming', 'in_progress'].includes(normalized)) return stateFor('running');
  if (['requested', 'queued', 'accepted', 'pending'].includes(normalized)) return stateFor('pending');
  if (['held', 'holding'].includes(normalized)) return stateFor('holding');
  if (['completed', 'succeeded', 'success', 'saved'].includes(normalized)) return stateFor('completed');
  if (['failed', 'error'].includes(normalized)) return stateFor('failed');
  if (['cancelled', 'canceled'].includes(normalized)) return stateFor('cancelled');
  if (normalized === 'unavailable') return stateFor('unavailable');
  if (normalized === 'loading') return stateFor('loading');
  if (normalized === 'interrupted') return stateFor('interrupted');
  return stateFor('no-data');
}
function palaceStatusText(state: string, error: string, database: string): string {
  if (error !== '') return error;
  if (state === 'saved') return `Saved to palace${database === '' ? '.' : ` in ${database}.`}`;
  if (state === 'failed') return 'Palace save failed. Retry is available.';
  if (state === 'unavailable') return 'Palace saving is unavailable.';
  if (state === 'loading') return 'Reading palace save status…';
  return 'Not saved to palace.';
}
// The destination conversation's dispatch state for the admitted answer, in the operator's words.
const PRIME_REPLY: Readonly<Record<string, string>> = {
  accepted: 'reply waiting to start', started: 'reply running', cancelling: 'reply stopping', held: 'reply held',
  interrupted: 'reply interrupted', completed: 'reply finished', recovered_completed: 'reply finished', failed: 'reply failed',
  cancelled: 'reply cancelled', abandoned_terminal: 'reply abandoned', abandoned_unobserved: 'reply abandoned',
};
function primeStatusText(status: string, error: string, operationState: string): string {
  if (error !== '') return error;
  if (status === 'sent') return `Sent to prime’s chat; ${PRIME_REPLY[operationState] ?? 'reply status unknown'}.`;
  if (status === 'preparing') return 'Preparing the answer for prime…';
  if (status === 'sending') return 'Sending to prime’s chat…';
  if (status === 'interrupted') return 'Send was interrupted before it was confirmed. Recheck before trying again.';
  if (status === 'ready' || status === 'not_sent') return 'Not sent to prime’s chat.';
  if (status === 'loading') return 'Reading send status…';
  return 'Prime send is unavailable.';
}
function timeLabel(value: string): string {
  if (value === '') return '—';
  const date = new Date(value);
  return Number.isNaN(date.valueOf()) ? '—' : date.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
}
function hostLabel(value: string): string {
  try { return new URL(value).host || value; } catch { return value; }
}
function sourceOpen(url: string, number: number, label: string, onOpenLink: ((url: string) => void) | undefined): ReactElement {
  if (onOpenLink === undefined) return <span className="browser-answer-page__source-unavailable" title="Link opening is unavailable until the host link action is attached.">Unavailable</span>;
  const activate = (event: MouseEvent<HTMLAnchorElement>): void => { if (event.type === 'auxclick' && event.button !== 1) return; event.preventDefault(); onOpenLink(url); };
  return <a href={url} onClick={activate} onAuxClick={activate} aria-label={`Open source ${number}: ${label}`}>Open</a>;
}

export function BrowserAnswerPage({ answer, progress, onFollowUp, followUpDisabled, onOpenLink }: BrowserAnswerPageProps): ReactElement {
  const state = presentationState(answer.state);
  const prompt = answer.prompt.trim() || '—';
  const source = answer.observedURL.trim();
  const sources = useMemo(() => browserAnswerSources(answer.text), [answer.text]);
  const running = ['running', 'streaming', 'in_progress', 'requested', 'queued', 'accepted', 'pending'].includes(answer.state.trim().toLowerCase());
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => { if (!running) return undefined; const timer = window.setInterval(() => setNow(Date.now()), 1000); return () => window.clearInterval(timer); }, [running]);
  const startedAt = Date.parse(answer.createdAt);
  const elapsed = running && !Number.isNaN(startedAt) ? `${Math.max(0, Math.round((now - startedAt) / 1000))}s` : '';
  const back = (): void => answer.onBackToPage();
  const unavailable = answer.state === 'unavailable';
  const hasText = answer.text.trim() !== '';
  const completed = ['completed', 'succeeded', 'success'].includes(answer.state.trim().toLowerCase());
  const palaceBusy = answer.palace.busy;
  const palaceUnavailable = answer.palace.state === 'unavailable';
  const primeVisible = answer.prime.busy || answer.prime.error !== '' || ['loading', 'preparing', 'sending', 'interrupted', 'failed', 'unavailable', 'sent'].includes(answer.prime.status);
  const palaceVisible = answer.palace.busy || answer.palace.error !== '' || ['failed', 'unavailable', 'saved'].includes(answer.palace.state);
  const palaceDisabled = !completed || !hasText || palaceBusy || answer.palace.state === 'saved';
  const palaceLabel = answer.palace.state === 'saved' ? 'Saved to palace' : palaceBusy ? 'Saving to palace…' : answer.palace.state === 'failed' ? 'Retry saving to palace' : 'Save to palace';
  const saveToPalace = (): void => { if (!palaceDisabled) answer.onSaveToPalace(); };
  const primeSent = answer.prime.status === 'sent';
  const primeDisabled = !completed || !hasText || answer.prime.busy || primeSent || answer.prime.status === 'unavailable';
  const primeLabel = primeSent ? "Sent to prime’s chat" : answer.prime.busy ? (answer.prime.status === 'preparing' ? 'Preparing send…' : answer.prime.status === 'sending' ? 'Sending to prime’s chat…' : 'Checking send…') : answer.prime.status === 'interrupted' ? 'Recheck send' : answer.prime.status === 'failed' ? 'Retry send to prime’s chat' : 'Send to prime’s chat';
  const sendToPrime = (): void => { if (!primeDisabled) (answer.prime.status === 'interrupted' ? answer.onRetryPrime : answer.onSendToPrime)(); };
  return <article className="browser-answer-page" aria-label="Generated answer"
    data-context-menu-message-id={answer.answerId} data-context-menu-markdown={answer.text}
    data-context-menu-failed="false">
    <div className="browser-answer-page__content">
      <div className="browser-answer-page__generated"><span className="browser-answer-page__badge"><svg viewBox="0 0 14 14" aria-hidden="true"><path d="m7 1.6 1.5 3.4 3.4 1.5-3.4 1.5L7 11.4 5.5 8 2.1 6.5 5.5 5z" /></svg>GENERATED</span><span>not a fetched page · back returns to {source === '' ? 'the page it was asked about' : hostLabel(source)}</span></div>
      <header className="browser-answer-page__header">
        <h1>{prompt}</h1>
        <div className="browser-answer-page__meta"><span className="browser-answer-page__author">{answer.authorLabel.trim() !== '' && <span className="browser-answer-page__avatar" aria-hidden="true">{answer.authorLabel.trim().slice(0, 2).toUpperCase()}</span>}{answer.authorLabel.trim() || '—'}</span><span>{timeLabel(answer.createdAt)}</span>{elapsed !== '' && <span>{elapsed}</span>}{running && progress && <span>{sourceProgressText(progress)}</span>}{sources.length > 0 && <span className="browser-answer-page__source-count">{sources.length} source{sources.length === 1 ? '' : 's'}</span>}<StatusIndicator state={state} /></div>
      </header>
      {answer.detail.trim() !== '' && <p className="browser-answer-page__detail">{answer.detail}</p>}
      <div className="browser-answer-page__body">
        {unavailable && <p className="browser-answer-page__notice">The text of this answer is not available.</p>}
        {!unavailable && !hasText && <p className="browser-answer-page__notice">No answer text yet.</p>}
        {hasText && <div data-context-menu-message-content=""><BrowserAnswerMarkdown text={answer.text} sources={sources} onOpenLink={onOpenLink} /></div>}
      </div>
      {sources.length > 0 && <section className="browser-answer-page__sources" aria-labelledby="browser-answer-sources"><div className="browser-answer-page__sources-heading"><span id="browser-answer-sources">SOURCES</span><span aria-hidden="true" /></div><ol>{sources.map((link, index) => <li key={link.href}><span>{index + 1}</span><span className="browser-answer-page__source-title">{link.label}</span><small>{hostLabel(link.href)}</small>{sourceOpen(link.href, index + 1, link.label, onOpenLink)}</li>)}</ol></section>}
      <div className="browser-answer-page__actions"><button type="button" className="browser-answer-page__action-primary" aria-disabled={primeDisabled || undefined} onClick={sendToPrime} title={!completed ? 'Send is available after the answer completes.' : undefined}><span>{primeLabel}</span></button>{primeSent && <button type="button" className="browser-answer-page__action-secondary" onClick={answer.onOpenPrime}><span>Open prime’s chat</span></button>}<button type="button" className="browser-answer-page__action-secondary" aria-disabled={palaceDisabled || undefined} onClick={saveToPalace} title={!completed ? 'Save is available after the answer completes.' : palaceUnavailable ? 'Palace saving is unavailable.' : undefined}><span>{palaceLabel}</span></button><button type="button" className="browser-answer-page__action-secondary" onClick={() => { if (!followUpDisabled) onFollowUp(); }} aria-disabled={followUpDisabled || undefined} title={followUpDisabled ? "Follow-up unavailable until browser input and the exact answer conversation are available" : undefined}><span>Ask a follow-up</span></button><button type="button" className="browser-answer-page__action-secondary" onClick={back}><span>Back to page</span></button>{answer.retryLabel !== '' && <button type="button" className="browser-answer-page__action-secondary" onClick={answer.onRetry}><span>{answer.retryLabel}</span></button>}</div>
      {primeVisible && <div className="browser-answer-page__prime-status" role="status" aria-live="polite"><StatusIndicator state={stateFor(answer.prime.status === 'loading' ? 'loading' : answer.prime.status === 'interrupted' ? 'interrupted' : answer.prime.status === 'sent' ? 'accepted' : answer.prime.status === 'failed' ? 'failed' : answer.prime.status === 'unavailable' ? 'unavailable' : answer.prime.status === 'preparing' || answer.prime.status === 'sending' ? 'pending' : 'empty')} /><span>{primeStatusText(answer.prime.status, answer.prime.error, answer.prime.operationState)}</span></div>}
      {palaceVisible && <div className="browser-answer-page__palace-status" role="status" aria-live="polite"><StatusIndicator state={stateFor(answer.palace.state === 'unsaved' ? 'empty' : answer.palace.state)} /><span>{palaceStatusText(answer.palace.state, answer.palace.error, answer.palace.database)}</span></div>}
    </div>
  </article>;
}

export default BrowserAnswerPage;
