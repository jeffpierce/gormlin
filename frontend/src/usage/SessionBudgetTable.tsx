import type { ReactElement } from 'react';
import type { UsageSessionBudget } from '../bridge/generated/usage.gen';
import { fullNumber } from './usageHistoryMath';

const standing = (percent: number): string => percent >= 100 ? 'Over budget' : percent >= 80 ? 'Past 80% warning' : 'Within budget';
const level = (percent: number): string => percent >= 100 ? 'over' : percent >= 80 ? 'warn' : 'ok';

interface Props { readonly sessions: readonly UsageSessionBudget[]; readonly total: number; readonly budget: number; readonly titles?: ReadonlyMap<string, string> }

export function SessionBudgetTable({ sessions, total, budget, titles }: Props): ReactElement {
  return <section className="usageDashboard__section" aria-labelledby="usage-session-budget">
    <h3 id="usage-session-budget">Session token budget</h3>
    <p className="usageDashboard__explanation">{budget > 0
      ? `Each conversation may use ${fullNumber(budget)} input plus output tokens. A warning is raised at 80% and again at 100%; turns are never held by it.`
      : 'No session budget is set. Set one in Admin, General, Session token budget, to be warned at 80% and 100% of a conversation.'}</p>
    {sessions.length === 0 ? <p className="usageDashboard__empty">No conversation has recorded tokens yet.</p> : <div className="usageDashboard__tableScroll">
      <table className="usageDashboard__table usageHistory__budgetTable"><caption className="usageHistory__srOnly">Conversations by total input plus output tokens</caption>
        <thead><tr><th scope="col">Conversation</th><th scope="col">Tokens</th>{budget > 0 ? <><th scope="col">Of budget</th><th scope="col">Standing</th></> : null}</tr></thead>
        <tbody>{sessions.map((s) => <tr key={s.conversation_id} className={budget > 0 ? `usageHistory__budgetRow--${level(s.percent)}` : undefined}>
          <th scope="row" title={`Conversation ${s.conversation_id}`}>{titles?.get(s.conversation_id)?.trim() || (titles?.has(s.conversation_id) ? 'Untitled conversation' : 'Conversation not in the current list')}</th>
          <td>{fullNumber(s.tokens)}</td>
          {budget > 0 ? <><td><span className="usageHistory__meter" aria-hidden="true"><span style={{ width: `${Math.min(100, s.percent)}%` }} /></span> {s.percent}%</td><td>{standing(s.percent)}</td></> : null}
        </tr>)}</tbody></table></div>}
    {total > sessions.length ? <p className="usageDashboard__muted">Showing the {sessions.length} busiest of {total} conversations.</p> : null}
  </section>;
}
