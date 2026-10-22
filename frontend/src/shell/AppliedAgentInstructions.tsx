import type { PalaceInstructionRef } from '../bridge/palaceWire';
import './AppliedAgentInstructions.css';
import { Tooltip } from '../primitives/tooltip';
import '../primitives/target-size/target-size.css';

export interface AppliedAgentDefinition {
  readonly standing_agent_id: string;
  readonly revision: number;
  readonly digest: string;
  readonly persona?: PalaceInstructionRef;
  readonly role?: PalaceInstructionRef;
}

const object = (value: unknown): Record<string, unknown> | null =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : null;

function reference(value: unknown): PalaceInstructionRef | undefined {
  const row = object(value);
  if (!row || typeof row.database !== 'string' || row.database === '' || !Number.isSafeInteger(row.memory_id)
    || (row.memory_id as number) <= 0 || typeof row.digest !== 'string' || !/^[a-f0-9]{64}$/.test(row.digest)) return undefined;
  return { database: row.database, memory_id: row.memory_id as number, digest: row.digest };
}

export function appliedAgentDefinition(value: unknown): AppliedAgentDefinition | undefined {
  const row = object(value);
  if (!row || typeof row.standing_agent_id !== 'string' || row.standing_agent_id === ''
    || !Number.isSafeInteger(row.revision) || (row.revision as number) <= 0
    || typeof row.digest !== 'string' || !/^[a-f0-9]{64}$/.test(row.digest)) return undefined;
  const persona = reference(row.persona), role = reference(row.role);
  if ((row.persona != null && !persona) || (row.role != null && !role)) return undefined;
  return { standing_agent_id: row.standing_agent_id, revision: row.revision as number, digest: row.digest, persona, role };
}

export function AppliedAgentInstructions({ definition, label }: { readonly definition?: AppliedAgentDefinition; readonly label: string }) {
  if (!definition) return <span className="gormlinTranscript__roleLabel">{label}</span>;
  return <Tooltip className="appliedAgentInstructions" placement="bottom" content={<>
    <span>{definition.standing_agent_id}</span>
    {(['persona', 'role'] as const).map((kind) => definition[kind] && <span key={kind}>{kind === 'persona' ? 'Soul' : 'Role'}: {definition[kind]!.database}:{definition[kind]!.memory_id}</span>)}
  </>}><button type="button" className="gormlinTranscript__roleLabel appliedAgentInstructions__trigger target-size" aria-label={`${label}, agent instructions`}>{label}</button></Tooltip>;
}
