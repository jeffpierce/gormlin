import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import type { AddAccountController } from '../admin/useAddAccount';
import type { OllamaSetupController } from './useOllamaSetup';

interface ReviewRow { readonly ok: boolean; readonly what: string; readonly note: string }

/** A row exists only for something a read in this flow observed. Nothing is assumed about what was not read. */
function reviewRows(ollama: OllamaSetupController, account: AddAccountController): ReviewRow[] {
  const rows: ReviewRow[] = [];
  const reply = ollama.reply; const state = reply?.setup_state;
  if (reply && state) {
    if (state.daemon_state === 'reachable') rows.push({ ok: true, what: `Ollama answered at ${reply.endpoint}`,
      note: 'This says the daemon responded, not that any particular model is pulled.' });
    else if (state.daemon_state === 'unreachable') rows.push({ ok: false, what: 'Ollama did not answer', note: 'Gormlin could not get an answer from the configured server, so nothing about its models is known.' });
    if (state.embedding_state === 'present') rows.push({ ok: true, what: `${state.configured_model} is present`,
      note: 'Found in the local model list, so the memory palace has something to embed with.' });
    else if (state.embedding_state === 'missing') rows.push({ ok: false, what: `${state.configured_model} was not found`, note: 'The configured server did not list this model as present.' });
  }
  if (account.route.id === 'openai-codex' && account.screen.source && account.screen.state.kind === 'healthy') rows.push({ ok: true, what: 'Codex CLI found',
    note: 'Gormlin can invoke it. Whether your subscription is active is between you and the CLI — the first request will tell you.' });
  return rows;
}

export interface OnboardingReviewProps {
  readonly ollama: OllamaSetupController;
  readonly account: AddAccountController;
}

/** The Review card: one row per observed fact, with the note saying what that observation does and does not show. */
export function OnboardingReview({ ollama, account }: OnboardingReviewProps) {
  const rows = reviewRows(ollama, account);
  if (rows.length === 0) return <div className="onboarding__checks">
    <div className="onboarding__checkRow">
      <StatusIndicator state={stateFor('pending')} showWord={false} inheritColor />
      <div className="onboarding__checkCopy"><strong>Nothing has been observed yet</strong><p>The local model check did not return a result.</p></div>
    </div>
  </div>;
  return <div className="onboarding__checks">
    {rows.map((row) => <div key={row.what} className={`onboarding__checkRow onboarding__checkRow--${row.ok ? 'ok' : 'warn'}`}>
      <StatusIndicator state={stateFor(row.ok ? 'completed' : 'pending')} showWord={false} inheritColor />
      <div className="onboarding__checkCopy"><strong>{row.what}</strong><p>{row.note}</p></div>
    </div>)}
  </div>;
}
