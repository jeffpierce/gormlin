import { useState } from 'react';
import { PERMISSION_LEVELS, type PermissionLevel, type PermissionRule } from '../bridge/securityClient';

interface Props {
  readonly rules: readonly PermissionRule[];
  readonly disabled: boolean;
  readonly onChange: (rules: readonly PermissionRule[]) => void;
}

const levelText: Record<PermissionLevel, string> = { ask: 'Ask first', always_allow: 'Always allow', deny: 'Deny', allow_conversation: 'Allow for this conversation' };
const blank = (): PermissionRule => ({ subject: '', agent: '*', scope: '*', level: 'ask' });

/** The rule table. Tools are allowed unless a rule here says otherwise; the most specific matching rule wins and deny beats ask beats allow on a tie. */
export function SecurityRules({ rules, disabled, onChange }: Props) {
  const [adding, setAdding] = useState<PermissionRule>(blank);
  const [problem, setProblem] = useState<string | null>(null);
  const add = () => {
    const rule = { subject: adding.subject.trim(), agent: adding.agent.trim(), scope: adding.scope.trim(), level: adding.level };
    if (rule.subject === '' || rule.agent === '' || rule.scope === '') { setProblem('Subject, agent and scope are each required; use * for any.'); return; }
    if (rules.some((existing) => existing.subject === rule.subject && existing.agent === rule.agent && existing.scope === rule.scope)) {
      setProblem('A rule for that subject, agent and scope already exists; remove it first to change its level.'); return;
    }
    setProblem(null); onChange([...rules, rule]); setAdding(blank());
  };
  return <div className="adminRuntime__card securityPanel__card">
    <h2>Permission rules</h2>
    <p className="adminRuntime__help" title={'Tools are allowed by default. A rule asks first, denies, or records an "Always allow". Subjects are a tool (fs), an action (fs.delete) or a remote MCP tool (mcp.remote.server.tool); scopes are *, path:C:\\folder, origin:https://host, mcp_server:name or palace_db:name.'}>Tools are allowed by default. Rules can ask or deny.</p>
    <p className="adminRuntime__help">One-time approval shows the exact message for reviewed send tools and the exact paths for Gormlin file deletes outside the project. Other MCP writes, shell commands, and computer use are not covered by exact-action approval.</p>
    {rules.length === 0 ? <p className="adminRuntime__help">No custom permission rules. Access-mode and exact-action checks still apply.</p> : <table className="securityPanel__table"><thead><tr><th>Subject</th><th>Agent</th><th>Scope</th><th>Level</th><th><span className="securityPanel__sr">Remove</span></th></tr></thead><tbody>
      {rules.map((rule, index) => <tr key={`${rule.subject}|${rule.agent}|${rule.scope}`}><td><code>{rule.subject}</code></td><td><code>{rule.agent}</code></td><td><code>{rule.scope}</code></td>
        <td><select aria-label={`Level for ${rule.subject}`} value={rule.level} disabled={disabled} onChange={(event) => onChange(rules.map((item, i) => i === index ? { ...item, level: event.target.value as PermissionLevel } : item))}>{PERMISSION_LEVELS.map((level) => <option key={level} value={level}>{levelText[level]}</option>)}</select></td>
        <td><button type="button" disabled={disabled} onClick={() => onChange(rules.filter((_, i) => i !== index))}>Remove</button></td></tr>)}
    </tbody></table>}
    <fieldset className="securityPanel__add" disabled={disabled}><legend>Add a rule</legend>
      <label className="adminRuntime__field">Subject<input value={adding.subject} placeholder="exec.run" onChange={(event) => setAdding({ ...adding, subject: event.target.value })} /></label>
      <label className="adminRuntime__field">Agent<input value={adding.agent} list="securityPanel-agents" onChange={(event) => setAdding({ ...adding, agent: event.target.value })} /></label>
      <label className="adminRuntime__field">Scope<input value={adding.scope} onChange={(event) => setAdding({ ...adding, scope: event.target.value })} /></label>
      <label className="adminRuntime__field">Level<select value={adding.level} onChange={(event) => setAdding({ ...adding, level: event.target.value as PermissionLevel })}>{PERMISSION_LEVELS.map((level) => <option key={level} value={level}>{levelText[level]}</option>)}</select></label>
      <button type="button" onClick={add}>Add rule</button>
      {problem && <p role="alert" className="adminRuntime__status">{problem}</p>}
    </fieldset>
  </div>;
}
