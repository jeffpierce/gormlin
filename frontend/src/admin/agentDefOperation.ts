import type { HostClient } from '../bridge/client';
import type { ConfigView, StandingAgentDefinition } from '../bridge/requestPolicyWire';
import type { PalaceMemory, PalaceMemoryMutation } from '../bridge/palaceWire';
import { AGENT_DATABASE, AgentDefRejected, saveAndReadback } from './agentDefPalace';

export type AgentDefPending =
  | { readonly phase: 'palace'; readonly agentId: string; readonly mutation: PalaceMemoryMutation; readonly definitionRevision: number }
  | { readonly phase: 'election'; readonly agentId: string; readonly memory: PalaceMemory; readonly definitionRevision: number;
      readonly commandId: string; readonly configRevision: number };

export class AgentDefUnconfirmed extends Error {
  constructor(readonly pending: AgentDefPending, cause: unknown) {
    super(`${pending.phase === 'palace' ? 'Palace save' : 'Agent election'} for ${pending.agentId} could not be confirmed after automatic retries: ${describe(cause)}`);
  }
}

const code = (cause: unknown): string => cause && typeof cause === 'object' && 'code' in cause && typeof cause.code === 'string'
  ? cause.code : '';
const describe = (cause: unknown): string => cause && typeof cause === 'object' && 'message' in cause && typeof cause.message === 'string'
  ? `${code(cause) ? `${code(cause)}: ` : ''}${cause.message}` : 'The host did not return a usable result.';
const pause = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));
const definitelyRejected = (cause: unknown): boolean => cause instanceof AgentDefRejected ||
  ['ERR-GENERATION-STALE', 'ERR-PROTOCOL-UNQUALIFIED', 'ERR-CONFIG-INVALID'].includes(code(cause));

async function retrySameCommand<T>(pending: AgentDefPending, attempt: () => Promise<T>): Promise<T> {
  let last: unknown;
  for (let index = 0; index < 6; index += 1) {
    if (index) await pause(Math.min(200 * 2 ** (index - 1), 3200));
    try { return await attempt(); }
    catch (cause) { if (definitelyRejected(cause)) throw cause; last = cause; }
  }
  throw new AgentDefUnconfirmed(pending, last);
}

export async function confirmPalaceSave(client: HostClient, pending: Extract<AgentDefPending, { phase: 'palace' }>): Promise<PalaceMemory> {
  try { return await retrySameCommand(pending, () => saveAndReadback(client, pending.mutation)); }
  catch (cause) {
    if (code(cause) === 'ERR-GENERATION-STALE') throw new AgentDefRejected(`Palace definition ${pending.agentId} changed while this draft was open. The draft was kept; no election was sent.`);
    throw cause;
  }
}

export function readConfigAfterPalaceSave(client: HostClient, pending: Extract<AgentDefPending, { phase: 'palace' }>): Promise<ConfigView> {
  return retrySameCommand(pending, () => client.readConfig());
}

export function electionFor(memory: PalaceMemory, definitionRevision: number, configRevision: number): Extract<AgentDefPending, { phase: 'election' }> {
  return { phase: 'election', agentId: memory.subject, memory, definitionRevision, configRevision, commandId: crypto.randomUUID() };
}

export interface ElectionResult { readonly config: ConfigView; readonly elected: StandingAgentDefinition; readonly superseded: boolean;
  readonly consumerErrors: readonly string[] }

export async function confirmElection(client: HostClient, initial: Extract<AgentDefPending, { phase: 'election' }>,
  onCommand: (command: Extract<AgentDefPending, { phase: 'election' }>) => void): Promise<ElectionResult> {
  let pending = initial;
  for (let revisionAttempt = 0; revisionAttempt < 4; revisionAttempt += 1) {
    const receipt = await retrySameCommand(pending, () => client.applyConfig({ command_id: pending.commandId,
      expected_revision: pending.configRevision, patch: { standing_agent: {
        standing_agent_id: pending.agentId, expected_definition_revision: pending.definitionRevision,
        election: { database: AGENT_DATABASE, memory_id: pending.memory.id, expected_updated_at: pending.memory.updated_at },
      } } }));
    if (receipt.command_id !== pending.commandId) throw new AgentDefRejected('The host returned a receipt for a different agent election.');
    if (receipt.outcome !== 'applied') {
      if (receipt.error_code === 'ERR-CONFIG-STALE' && revisionAttempt < 3) {
        const current = await retrySameCommand(pending, () => client.readConfig());
        const agent = current.standing_agents.find((item) => item.standing_agent_id === pending.agentId);
        if ((agent?.revision ?? 0) !== pending.definitionRevision)
          throw new AgentDefRejected(`Agent ${pending.agentId} changed while the election was being prepared. Its Palace source was saved; the newer agent election was preserved.`);
        pending = { ...pending, commandId: crypto.randomUUID(), configRevision: current.revision };
        onCommand(pending);
        continue;
      }
      throw new AgentDefRejected(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`);
    }
    const observed = await retrySameCommand(pending, () => client.readConfig());
    const elected = observed.standing_agents.find((item) => item.standing_agent_id === pending.agentId);
    if (!elected || elected.revision < pending.definitionRevision + 1)
      throw new AgentDefUnconfirmed(pending, new Error('The applied election is not visible in configuration readback.'));
    if (elected.revision === pending.definitionRevision + 1 &&
      (elected.source?.reference.memory_id !== pending.memory.id || elected.source.reference.database !== AGENT_DATABASE))
      throw new AgentDefRejected(`The election receipt for ${pending.agentId} does not match the current source readback.`);
    return { config: observed, elected, superseded: elected.revision > pending.definitionRevision + 1,
      consumerErrors: receipt.consumer_errors };
  }
  throw new AgentDefRejected(`Agent ${pending.agentId} changed repeatedly while electing its Palace source. The source is saved; no new election was confirmed.`);
}
