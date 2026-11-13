import { RUNTIME_KEYS, runtimeLines, type AgentRuntimeDraft } from './agentRuntime';

// A standing agent is three Palace agents-database entries named by its
// agent_def entry (project lead, 2026-10-27: "It takes a soul entry, a role entry,
// and agent_instructions entry, no hashes, no nothing").
export const AGENTS_DATABASE = 'agents';
/** The primary agent: it can't be retired, and Admin never deletes its agent_def. */
export const PRIME_ID = 'agent:prime:main';

export type AgentLayer = 'soul' | 'role' | 'agent_instructions';
export const AGENT_LAYERS: readonly { readonly key: AgentLayer; readonly label: string; readonly help: string }[] = [
  { key: 'soul', label: 'Soul', help: 'Who the agent is: its voice and values.' },
  { key: 'role', label: 'Role', help: 'The job it does.' },
  { key: 'agent_instructions', label: 'Agent instructions', help: 'Its operating rules.' },
];

export interface AgentDefFields {
  readonly name: string;
  readonly enabled: boolean;
  readonly standing: boolean;
  readonly entries: Readonly<Record<AgentLayer, number | null>>;
  /** When given, the runtime keys are rewritten from it; when absent they are kept as written. */
  readonly runtime?: AgentRuntimeDraft;
}

const MANAGED = new Set(['name', 'enabled', 'standing', 'soul', 'role', 'agent_instructions']);

/** Rewrites only the managed keys of an agent_def body; every other line
 * (thinking, thinkingLevel, and the runtime keys without a draft) is kept as written. */
export function writeAgentDefFields(existing: string, fields: AgentDefFields): string {
  const kept = existing.split('\n').filter((line) => {
    const key = (line.split(':', 1)[0]?.trim() ?? '').replace(/\[\d*\]$/, '');
    return line.trim() !== '' && !MANAGED.has(key) && !(fields.runtime && (RUNTIME_KEYS as readonly string[]).includes(key));
  });
  const lines = [`name: ${JSON.stringify(fields.name)}`, `enabled: ${fields.enabled}`, `standing: ${fields.standing}`];
  for (const layer of AGENT_LAYERS) {
    const entry = fields.entries[layer.key];
    if (entry !== null) lines.push(`${layer.key}: ${entry}`);
  }
  if (fields.runtime) lines.push(...runtimeLines(fields.runtime));
  return [...lines, ...kept].join('\n') + '\n';
}

export const commandId = (purpose: string): string =>
  `admin-agent-${purpose}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
