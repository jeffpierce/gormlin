import './AppliedAgentInstructions.css';
import { Tooltip } from '../primitives/tooltip';
import '../primitives/target-size/target-size.css';

// RQ-58 (project lead, 2026-09-24): "Tooltip, unfoldable `agent:prime:main` part that
// shows soul role and instruction agent DB entry numbers, but nothing shown by
// default". revision is the agent_def entry number.
export interface AppliedAgentDefinition {
  readonly standing_agent_id: string;
  readonly revision: number;
  readonly soul_entry?: number;
  readonly role_entry?: number;
  readonly agent_instructions_entry?: number;
}

const object = (value: unknown): Record<string, unknown> | null =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : null;
const entry = (value: unknown): number | undefined => Number.isSafeInteger(value) && (value as number) > 0 ? value as number : undefined;

export function appliedAgentDefinition(value: unknown): AppliedAgentDefinition | undefined {
  const row = object(value);
  if (!row || typeof row.standing_agent_id !== 'string' || row.standing_agent_id === ''
    || !Number.isSafeInteger(row.revision) || (row.revision as number) <= 0) return undefined;
  return { standing_agent_id: row.standing_agent_id, revision: row.revision as number,
    soul_entry: entry(row.soul_entry), role_entry: entry(row.role_entry), agent_instructions_entry: entry(row.agent_instructions_entry) };
}

export function AppliedAgentInstructions({ definition, label }: { readonly definition?: AppliedAgentDefinition; readonly label: string }) {
  if (!definition) return <span className="gormlinTranscript__roleLabel">{label}</span>;
  const rows: readonly [string, number | undefined][] = [['agent_def', definition.revision], ['Soul', definition.soul_entry],
    ['Role', definition.role_entry], ['Instructions', definition.agent_instructions_entry]];
  return <Tooltip className="appliedAgentInstructions" placement="bottom" content={<>
    <span>{definition.standing_agent_id}</span>
    {rows.map(([name, number]) => number !== undefined && <span key={name}>{name}: agents #{number}</span>)}
  </>}><button type="button" className="gormlinTranscript__roleLabel appliedAgentInstructions__trigger target-size" aria-label={`${label}, agent entries`}>{label}</button></Tooltip>;
}
