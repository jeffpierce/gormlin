import type { ReactElement } from 'react';
import type { UsageSessionBudget, UsageSessionReplayCoverage } from '../bridge/generated/usage.gen';
import { fullNumber } from './usageHistoryMath';
import { sessionBudgetText, sessionReplayText } from './sessionBudgetText';

interface Props {
  readonly sessions: readonly UsageSessionBudget[];
  readonly total: number;
  readonly budget: number;
  readonly replay: UsageSessionReplayCoverage;
  readonly stale?: boolean;
  readonly titles?: ReadonlyMap<string, string>;
}

export function SessionBudgetTable({ sessions, total, budget, replay, stale = false, titles }: Props): ReactElement {
  return <section className="usageDashboard__section" aria-labelledby="usage-session-budget">
    <h3 id="usage-session-budget">Session token budget{stale ? ' (retained, not current)' : ''}</h3>
    <p className="usageDashboard__explanation">{budget > 0
      ? `The warning budget is ${fullNumber(budget)} input plus output tokens per conversation. Warnings mark the 80% and 100% thresholds; turns are never held. Committed changes update standing immediately, including idle conversations.`
      : 'No session budget is set. Set one in Admin, General, Session token budget, for 80% and 100% threshold warnings.'}</p>
    <p className="usageDashboard__explanation">{sessionReplayText(replay)}</p>
    {sessions.length === 0 ? <p className="usageDashboard__empty">{replay.complete ? 'No finalized provider requests are recorded for a conversation yet.' : 'No conversation rows are available from the readable history. Usage may be missing.'}</p> : <div className="usageDashboard__tableScroll usageHistory__budgetScroll" role="region" aria-label="Session budget evidence" tabIndex={0}>
      <table className="usageDashboard__table usageHistory__budgetTable"><caption className="usageHistory__srOnly">Conversations by known input plus output subtotal{stale ? ', retained values are not current' : ''}</caption>
        <thead><tr><th scope="col">Conversation</th><th scope="col">Token evidence</th>{budget > 0 ? <><th scope="col">Of budget</th><th scope="col">Standing</th></> : null}<th scope="col">Coverage</th></tr></thead>
        <tbody>{sessions.map((s) => {
          const text = sessionBudgetText(s, budget);
          return <tr key={s.conversation_id} className={!stale && budget > 0 ? `usageHistory__budgetRow--${text.level}` : undefined}>
            <th scope="row" title={`Conversation ${s.conversation_id}`}>{titles?.get(s.conversation_id)?.trim() || (titles?.has(s.conversation_id) ? 'Untitled conversation' : 'Conversation not in the current list')}</th>
            <td>{text.tokens}</td>
            {budget > 0 ? <><td>{s.percent != null ? <span className="usageHistory__meter" aria-hidden="true"><span style={{ width: `${Math.max(0, Math.min(100, s.percent))}%` }} /></span> : null} {text.percent}</td><td>{stale ? `Last reading: ${text.standing}` : text.standing}</td></> : null}
            <td>{text.evidence}</td>
          </tr>;
        })}</tbody></table></div>}
    {total > sessions.length ? <p className="usageDashboard__muted">Showing the {sessions.length} largest known subtotals of {total} retained conversations. An unlisted conversation is not necessarily unused.</p> : null}
  </section>;
}
