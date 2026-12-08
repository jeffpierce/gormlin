import { useState } from 'react';
import { containerEgressConflict } from '../bridge/securityClient';
import { EGRESS_MODES, type AgentEgress, type AgentSandbox, type EgressMode, type SandboxMode } from '../bridge/securityClient';

import { SecurityAllowlist } from './SecurityAllowlist';

interface Props {
  readonly sandboxes: readonly AgentSandbox[];
  readonly egress: readonly AgentEgress[];
  readonly disabled: boolean;
  readonly onSandboxes: (rows: readonly AgentSandbox[]) => void;
  readonly onEgress: (rows: readonly AgentEgress[]) => void;
}

const egressText: Record<EgressMode, string> = {
  default: 'Default: block only link-local, cloud-metadata and Gormlin\'s own ports',
  deny_private: 'Also block loopback and private (LAN) addresses',
  allowlist: 'Allow only the hosts listed',
};
const hostsOf = (text: string): readonly string[] => text.split(/\r?\n/).map((line) => line.trim()).filter((line) => line !== '');

/** Per-agent sandbox mode and egress. An agent with no row uses the OS sandbox and default egress. */
export function SecurityAgents({ sandboxes, egress, disabled, onSandboxes, onEgress }: Props) {
  const [box, setBox] = useState<{ agent: string; mode: SandboxMode; image: string }>({ agent: '', mode: 'os', image: '' });
  const [out, setOut] = useState<{ agent: string; mode: EgressMode; hosts: string }>({ agent: '', mode: 'default', hosts: '' });
  const [problem, setProblem] = useState<string | null>(null);
  const addBox = () => {
    const agent = box.agent.trim(); const image = box.image.trim();
    if (agent === '') { setProblem('Name the agent for the sandbox row.'); return; }
    if (sandboxes.some((row) => row.agent === agent)) { setProblem(`${agent} already has a sandbox row; remove it first.`); return; }
    if (box.mode === 'container' && image === '') { setProblem('A container sandbox needs the image you choose.'); return; }
    setProblem(null); onSandboxes([...sandboxes, box.mode === 'container' ? { agent, mode: 'container', image } : { agent, mode: 'os' }]); setBox({ agent: '', mode: 'os', image: '' });
  };
  const addOut = () => {
    const agent = out.agent.trim(); const allow = hostsOf(out.hosts);
    if (agent === '') { setProblem('Name the agent for the egress row.'); return; }
    if (egress.some((row) => row.agent === agent)) { setProblem(`${agent} already has an egress row; remove it first.`); return; }
    if (out.mode === 'allowlist' && allow.length === 0) { setProblem('An allowlist needs at least one host.'); return; }
    setProblem(null); onEgress([...egress, out.mode === 'allowlist' ? { agent, mode: 'allowlist', allow } : { agent, mode: out.mode }]); setOut({ agent: '', mode: 'default', hosts: '' });
  };
  const conflict = (agent: string) => containerEgressConflict(sandboxes.find((row) => row.agent === agent), egress.find((row) => row.agent === agent));
  const conflictNote = (agent: string) => { const text = conflict(agent); return text === null ? null : <span role="alert" className="adminRuntime__status">Launch refused: {text}. Change this agent's egress or sandbox row.</span>; };
  return <>
    <div className="adminRuntime__card securityPanel__card">
      <h2>Agent sandboxes</h2>
      <p className="adminRuntime__help" title="Commands an agent runs and the MCP servers it starts write only to the workspace and temp folders (the full tier lifts the write limit) and never read the data root or OS credential stores. Containers are opt-in per agent, with the image you choose.">Agent commands default to workspace and temp folders only.</p>
      {sandboxes.length === 0 ? <p className="adminRuntime__help">No overrides: every agent uses the OS sandbox.</p> : <ul className="adminRuntime__list">{sandboxes.map((row) => <li key={row.agent}><strong><code>{row.agent}</code></strong><span>{row.mode === 'container' ? <>Container · image <code>{row.image}</code></> : 'OS sandbox'} {conflictNote(row.agent)}</span><button type="button" disabled={disabled} onClick={() => onSandboxes(sandboxes.filter((item) => item.agent !== row.agent))}>Remove</button></li>)}</ul>}
      <fieldset className="securityPanel__add" disabled={disabled}><legend>Add a sandbox row</legend>
        <label className="adminRuntime__field">Agent<input value={box.agent} list="securityPanel-agents" onChange={(event) => setBox({ ...box, agent: event.target.value })} /></label>
        <label className="adminRuntime__field">Mode<select value={box.mode} onChange={(event) => setBox({ ...box, mode: event.target.value as SandboxMode })}><option value="os">OS sandbox</option><option value="container">Container</option></select></label>
        {box.mode === 'container' && <label className="adminRuntime__field">Image<input value={box.image} placeholder="registry/name:tag" onChange={(event) => setBox({ ...box, image: event.target.value })} /></label>}
        <button type="button" onClick={addBox}>Add sandbox row</button>
      </fieldset>
    </div>
    <div className="adminRuntime__card securityPanel__card">
      <h2>Agent egress</h2>
      <p className="adminRuntime__help" title="Servers and providers you configured are not filtered.">In Full access, configured site blocks apply to the agent’s browsing and fetching. The agent’s shell commands are not filtered by the browsing guard. With a non-default egress rule, the OS sandbox refuses to run commands, and a container enforces the rule through its network mode.</p>
      {egress.length === 0 ? <p className="adminRuntime__help">No overrides: every agent uses default egress.</p> : <ul className="adminRuntime__list">{egress.map((row) => <li key={row.agent}><strong><code>{row.agent}</code></strong><span>{egressText[row.mode]} {conflictNote(row.agent)}</span>{row.mode === 'allowlist' && <SecurityAllowlist key={(row.allow ?? []).join('\n')} hosts={row.allow ?? []} disabled={disabled} onSave={(allow) => onEgress(egress.map((item) => item.agent === row.agent ? { agent: row.agent, mode: 'allowlist', allow } : item))} />}<button type="button" disabled={disabled} onClick={() => onEgress(egress.filter((item) => item.agent !== row.agent))}>Remove</button></li>)}</ul>}
      <fieldset className="securityPanel__add" disabled={disabled}><legend>Add an egress row</legend>
        <label className="adminRuntime__field">Agent<input value={out.agent} list="securityPanel-agents" onChange={(event) => setOut({ ...out, agent: event.target.value })} /></label>
        <label className="adminRuntime__field">Mode<select value={out.mode} onChange={(event) => setOut({ ...out, mode: event.target.value as EgressMode })}>{EGRESS_MODES.map((mode) => <option key={mode} value={mode}>{egressText[mode]}</option>)}</select></label>
        {out.mode === 'allowlist' && <label className="adminRuntime__field">Allowed hosts, one per line<textarea rows={3} value={out.hosts} onChange={(event) => setOut({ ...out, hosts: event.target.value })} /></label>}
        <button type="button" onClick={addOut}>Add egress row</button>
      </fieldset>
      {problem && <p role="alert" className="adminRuntime__status">{problem}</p>}
    </div>
  </>;
}
