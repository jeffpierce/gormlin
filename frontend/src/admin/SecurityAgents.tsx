import { useState } from 'react';
import { containerEgressConflict } from '../bridge/securityClient';
import { EGRESS_MODES, type AgentEgress, type AgentSandbox, type EgressMode, type SandboxMode } from '../bridge/securityClient';

import { SecurityAllowlist } from './SecurityAllowlist';

interface Props {
  readonly agentIds: readonly string[];
  readonly sandboxes: readonly AgentSandbox[];
  readonly egress: readonly AgentEgress[];
  readonly disabled: boolean;
  readonly sandboxDisabled: boolean;
  readonly sandboxStatus: string | null;
  readonly onSandboxes: (rows: readonly AgentSandbox[]) => Promise<boolean>;
  readonly onEgress: (rows: readonly AgentEgress[]) => void;
}

const egressText: Record<EgressMode, string> = {
  default: 'Default: block only link-local, cloud-metadata and Gormlin\'s own ports',
  deny_private: 'Also block loopback and private (LAN) addresses',
  allowlist: 'Allow only the hosts listed',
};
const hostsOf = (text: string): readonly string[] => text.split(/\r?\n/).map((line) => line.trim()).filter((line) => line !== '');
const SANDBOX_AGENT_WILDCARD = '*';

/** The saved settings' answer for one agent when it was chosen. A save replaces only that agent's own row, so the pick, not the latest props, is what the replacement is checked against. */
interface SandboxPick {
  readonly agent: string;
  /** The agent's own row when chosen, or null when it had none. */
  readonly own: AgentSandbox | null;
  /** The '*' row that applied to this agent when chosen; null for '*' itself and for no wildcard. */
  readonly inherited: AgentSandbox | null;
}

interface BoxDraft {
  readonly agent: string;
  readonly mode: SandboxMode;
  readonly image: string;
  /** What the saved settings said at selection; null while no agent is chosen. */
  readonly pick: SandboxPick | null;
}

const EMPTY_BOX: BoxDraft = { agent: '', mode: 'os', image: '', pick: null };
const rowOf = (rows: readonly AgentSandbox[], agent: string): AgentSandbox | null => rows.find((row) => row.agent === agent) ?? null;
// A specific agent with no row of its own falls back to the '*' row (internal/sandbox Confiner.Sandbox), so the
// wildcard is part of the saved answer only then; a row for '*' is itself, not an inheritance.
const pickOf = (rows: readonly AgentSandbox[], agent: string): SandboxPick => {
  const own = rowOf(rows, agent);
  const inherited = own !== null || agent === SANDBOX_AGENT_WILDCARD ? null : rowOf(rows, SANDBOX_AGENT_WILDCARD);
  return { agent, own, inherited };
};
const sameSavedRow = (a: AgentSandbox | null, b: AgentSandbox | null): boolean => {
  if (a === null || b === null) return a === b;
  if (a.agent !== b.agent || a.mode !== b.mode) return false;
  return a.mode === 'container' ? (a.image ?? '') === (b.image ?? '') : true;
};
const samePick = (pick: SandboxPick, now: SandboxPick): boolean =>
  pick.agent === now.agent && sameSavedRow(pick.own, now.own) && sameSavedRow(pick.inherited, now.inherited);
const savedRowText = (row: AgentSandbox): string => row.mode === 'container' ? `Container · image ${row.image ?? ''}` : 'OS sandbox';
const savedText = (pick: SandboxPick): string => pick.own !== null ? `its own row: ${savedRowText(pick.own)}`
  : pick.inherited !== null ? `inherited from *: ${savedRowText(pick.inherited)}` : 'no row: OS sandbox by default';
const staleText = (now: SandboxPick): string =>
  `The saved sandbox for ${now.agent} changed after you chose it (now ${savedText(now)}). Nothing was saved: choose ${now.agent} again in the Agent list to reload the current row.`;

/** Per-agent sandbox mode and egress. An agent with no row uses the OS sandbox and default egress. */
export function SecurityAgents({ agentIds, sandboxes, egress, disabled, sandboxDisabled, sandboxStatus, onSandboxes, onEgress }: Props) {
  const [box, setBox] = useState<BoxDraft>(EMPTY_BOX);
  const [sandboxBusy, setSandboxBusy] = useState(false);
  const [sandboxProblem, setSandboxProblem] = useState<string | null>(null);
  const [out, setOut] = useState<{ agent: string; mode: EgressMode; hosts: string }>({ agent: '', mode: 'default', hosts: '' });
  const [problem, setProblem] = useState<string | null>(null);
  const locked = disabled || sandboxDisabled || sandboxBusy;
  const knownAgent = (agent: string) => agent === SANDBOX_AGENT_WILDCARD || agentIds.some((id) => id === agent);
  const changeBox = (next: BoxDraft) => { setBox(next); setSandboxProblem(null); };
  // Choosing an agent already listed loads its row so saving explicitly replaces it, and records
  // what the saved settings said about that agent then: its own row or its absence, plus the
  // wildcard it inherits. A later prop push never rebases the draft; a save whose pick no longer
  // matches is refused with an alert, so a stale draft cannot silently replace someone's row.
  const chooseAgent = (agent: string) => {
    if (agent === '') { changeBox(EMPTY_BOX); return; }
    const pick = pickOf(sandboxes, agent);
    changeBox({ agent, mode: pick.own?.mode ?? 'os', image: pick.own?.image ?? '', pick });
  };
  const pickNow = box.agent === '' ? null : pickOf(sandboxes, box.agent);
  const stale = box.pick !== null && pickNow !== null && !samePick(box.pick, pickNow);
  // One alert area: a save attempt's own message wins, else the pick no longer matching the
  // saved rows is shown as soon as the props diverge, before anything is typed or clicked.
  const alertText = sandboxProblem ?? (stale && pickNow !== null ? staleText(pickNow) : null);
  const saveBox = async () => {
    if (locked) return;
    const agent = box.agent; const image = box.image;
    if (agent === '') { setSandboxProblem('Choose the agent for the sandbox override.'); return; }
    if (!knownAgent(agent)) { setSandboxProblem(`${agent} is not on the current roster. Choose an exact agent from the list.`); return; }
    const now = pickOf(sandboxes, agent);
    if (box.pick === null || !samePick(box.pick, now)) { setSandboxProblem(staleText(now)); return; }
    if (box.mode === 'container') {
      if (image.trim() === '') { setSandboxProblem('A container sandbox needs the image you choose.'); return; }
      if (/\s/.test(image)) { setSandboxProblem('An image reference must not contain whitespace.'); return; }
      if (image.startsWith('-')) { setSandboxProblem('An image reference must not start with a dash.'); return; }
    }
    const row: AgentSandbox = box.mode === 'container' ? { agent, mode: 'container', image } : { agent, mode: 'os' };
    const next = now.own !== null ? sandboxes.map((item) => item.agent === agent ? row : item) : [...sandboxes, row];
    setSandboxProblem(null); setSandboxBusy(true);
    try {
      // false: the panel shows why beside the controls, and the fields stay for a retry.
      if (await onSandboxes(next)) setBox(EMPTY_BOX);
    } finally { setSandboxBusy(false); }
  };
  const removeBox = async (agent: string) => {
    if (locked) return;
    setSandboxBusy(true);
    try { await onSandboxes(sandboxes.filter((item) => item.agent !== agent)); } finally { setSandboxBusy(false); }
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
      <p className="adminRuntime__help" title="Commands an agent runs and the MCP servers it starts write only to the workspace and temp folders (the full tier lifts the write limit) and never read the data root or OS credential stores. Containers are opt-in per agent, with the image you choose.">Agent commands default to workspace and temp folders only. Container sandboxes apply to Full access exec commands; Project access refuses them. Sandbox rows do not change egress, which defaults unless an egress row is set.</p>
      {sandboxes.length === 0 ? <p className="adminRuntime__help">No overrides: every agent uses the OS sandbox.</p> : <ul className="adminRuntime__list">{sandboxes.map((row) => <li key={row.agent}><strong><code>{row.agent}</code></strong>{!knownAgent(row.agent) && <span className="adminRuntime__status"> Not on the current roster.</span>}<span>{row.mode === 'container' ? <>Container · image <code>{row.image}</code></> : 'OS sandbox'} {conflictNote(row.agent)}</span><button type="button" disabled={locked} onClick={() => void removeBox(row.agent)}>Remove sandbox override</button></li>)}</ul>}
      {sandboxDisabled && <p className="adminRuntime__notice">Save or discard your other pending security settings first to change sandboxes.</p>}
      <fieldset className="securityPanel__add" disabled={locked}><legend>Save a sandbox override</legend>
        <label className="adminRuntime__field">Agent<select value={box.agent} onChange={(event) => chooseAgent(event.target.value)}><option value="">Choose an agent</option>{agentIds.map((id) => <option key={id} value={id}>{id}{sandboxes.some((row) => row.agent === id) ? ' (listed row)' : ''}</option>)}<option value="*">* (agents without their own row)</option></select></label>
        {box.pick !== null && box.pick.own === null && box.pick.inherited !== null && <p className="adminRuntime__help">{box.agent} has no row of its own and takes <code>*</code>: {savedRowText(box.pick.inherited)}. Saving here gives {box.agent} its own row, which applies instead of <code>*</code>.</p>}
        <label className="adminRuntime__field">Mode<select value={box.mode} onChange={(event) => changeBox({ ...box, mode: event.target.value as SandboxMode })}><option value="os">OS sandbox</option><option value="container">Container</option></select></label>
        {box.mode === 'container' && <label className="adminRuntime__field">Image<input value={box.image} placeholder="registry/name:tag" onChange={(event) => changeBox({ ...box, image: event.target.value })} /></label>}
        <button type="button" onClick={() => void saveBox()}>Save sandbox override</button>
        {sandboxStatus && <p role="status" className="adminRuntime__status">{sandboxStatus}</p>}
      </fieldset>
      {alertText !== null && <p role="alert" className="adminRuntime__status">{alertText}</p>}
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
