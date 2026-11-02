import type { HostClient } from '../bridge/client';
import type { PalaceMemorySummary } from '../bridge/generated/palace.gen';
import { AGENT_LAYERS, AGENTS_DATABASE, type AgentLayer } from './agentEntries';

const PAGE = 100;

/** Every active agents-database entry of each layer's memory_type, read page by page so none is dropped. */
export async function listAgentEntries(client: HostClient): Promise<Record<AgentLayer, readonly PalaceMemorySummary[]>> {
  const out: Record<AgentLayer, PalaceMemorySummary[]> = { soul: [], role: [], agent_instructions: [] };
  for (const layer of AGENT_LAYERS) {
    for (let offset = 0; ; offset += PAGE) {
      const page = await client.palaceMemoryQuery({ database: AGENTS_DATABASE, text: layer.key, archive: 'active', offset, limit: PAGE });
      out[layer.key].push(...page.memories.filter((memory) => memory.memory_type === layer.key));
      if (offset + PAGE >= page.total) break;
    }
  }
  return out;
}
