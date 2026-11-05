import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { StandingAgentRefusal } from '../bridge/configClient';
import type { PalaceMemory } from '../bridge/generated/palace.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { AGENTS_DATABASE, PRIME_ID, commandId } from './agentEntries';

const causeOf = (reason: unknown): string => reason instanceof Error ? reason.message
  : reason && typeof reason === 'object' && 'message' in reason && typeof reason.message === 'string' ? reason.message : 'The Palace agents database is unavailable.';

export interface UnreadableAgentRowProps {
  readonly client: HostClient;
  readonly refusal: StandingAgentRefusal;
  readonly disabled: boolean;
  /** Runs after the host deleted the entry, so the panel can read the roster again. */
  readonly onDeleted: (agentId: string, entry: number) => Promise<void> | void;
}

/** An agent the host can't read: its cause, and (for one agent_def entry that
 * isn't Prime's) a Delete that confirms inline and removes that entry through
 * the same Palace memory write and updated_at check Admin's edits use. */
export function UnreadableAgentRow({ client, refusal, disabled, onDeleted }: UnreadableAgentRowProps) {
  const [confirming, setConfirming] = useState<PalaceMemory | null>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const agentId = refusal.standing_agent_id;
  const entry = refusal.agent_def_entry;
  const ask = async () => {
    if (!entry) return;
    setBusy(true); setProblem(null);
    try {
      const memory = await client.palaceMemoryGet({ database: AGENTS_DATABASE, memory_id: entry });
      if (memory.memory_type !== 'agent_def' || memory.subject !== agentId) setProblem(`Not deleted: agents entry #${entry} is no longer the agent_def for ${agentId}. Reload agents.`);
      else setConfirming(memory);
    } catch (reason) { setProblem(`Not deleted: ${causeOf(reason)}`); }
    finally { setBusy(false); }
  };
  const remove = async () => {
    if (!confirming) return;
    const { written_by: _writtenBy, ...memory } = confirming;
    setBusy(true); setProblem(null);
    try {
      await client.palaceMemoryMutate({ command_id: commandId('agent-def-delete'), database: AGENTS_DATABASE, action: 'delete', expected_updated_at: confirming.updated_at, memory });
      setConfirming(null);
      await onDeleted(agentId, memory.id);
    } catch (reason) { setConfirming(null); setProblem(`Not deleted: ${causeOf(reason)}`); }
    finally { setBusy(false); }
  };

  return <div className="standingAgents__refusal">
    <StatusIndicator state={stateFor('unavailable')} showWord={false} />
    <span><strong>{agentId}</strong><small>{refusal.cause}</small>
      {problem && <small role="alert">{problem}</small>}
      {confirming ? <span className="standingAgents__confirm" role="group" aria-label={`Confirm deleting ${agentId}`}>
        <em>Delete agents entry #{confirming.id}, the agent_def for {agentId}? It is removed from the agents database and can't be restored.</em>
        <button type="button" className="standingAgents__rowAction" onClick={() => void remove()} disabled={busy || disabled}>Delete {agentId}</button>
        <button type="button" className="standingAgents__rowAction" onClick={() => setConfirming(null)} disabled={busy}>Cancel</button>
      </span> : entry && agentId !== PRIME_ID ? <button type="button" className="standingAgents__rowAction" onClick={() => void ask()} disabled={busy || disabled}>Delete</button> : null}
    </span>
  </div>;
}
