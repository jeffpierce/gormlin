import type { HostClient } from '../bridge/client';
import type { PalaceMemory, PalaceMemoryMutation } from '../bridge/palaceWire';

export class AgentDefRejected extends Error {}

export const AGENT_DATABASE = 'agents';

export async function findAgentDef(client: HostClient, id: string): Promise<PalaceMemory | null> {
  const matches: number[] = [];
  let offset = 0;
  for (;;) {
    const page = await client.palaceMemoryQuery({ database: AGENT_DATABASE, archive: 'active', offset, limit: 100 });
    for (const row of page.memories) if (row.memory_type === 'agent_def' && row.subject === id) matches.push(row.id);
    offset += page.memories.length;
    if (offset >= page.total || page.memories.length === 0) break;
  }
  if (matches.length > 1) throw new Error(`Multiple active Palace agent_def memories have Subject ${id}. Resolve the duplicate before election.`);
  if (matches.length === 0) return null;
  const memory = await client.palaceMemoryGet({ database: AGENT_DATABASE, memory_id: matches[0] });
  if (memory.archived || memory.memory_type !== 'agent_def' || memory.subject !== id) throw new AgentDefRejected('The Palace definition changed during lookup. This draft was kept.');
  return memory;
}

export function mutationFor(id: string, body: string, source: PalaceMemory | null): PalaceMemoryMutation {
  const memory: PalaceMemory = source ? { ...source, content: body } : {
    id: 0, created_at: '', updated_at: '', memory_type: 'agent_def', subject: id, content: body,
    keywords: [], tags: [], foundational: false, archived: false,
  };
  return { command_id: crypto.randomUUID(), database: AGENT_DATABASE, action: 'save',
    expected_updated_at: source?.updated_at ?? '', memory };
}

export async function saveAndReadback(client: HostClient, mutation: PalaceMemoryMutation): Promise<PalaceMemory> {
  const receipt = await client.palaceMemoryMutate(mutation);
  if (receipt.action !== 'save' || receipt.database !== mutation.database || receipt.memory.id <= 0
    || receipt.memory.content !== mutation.memory.content || receipt.memory.subject !== mutation.memory.subject
    || receipt.memory.memory_type !== 'agent_def') throw new AgentDefRejected('The Palace save receipt did not match this agent definition.');
  const saved = await client.palaceMemoryGet({ database: mutation.database, memory_id: receipt.memory.id });
  if (saved.updated_at !== receipt.memory.updated_at || saved.content !== mutation.memory.content
    || saved.subject !== mutation.memory.subject || saved.memory_type !== 'agent_def' || saved.archived)
    throw new AgentDefRejected('The Palace definition changed after saving. Its new version was not elected over the current source.');
  return saved;
}
