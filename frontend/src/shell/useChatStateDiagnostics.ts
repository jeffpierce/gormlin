import { useEffect, useRef } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { ChatStateCauses } from './chatStateReports';
import { reconcileChatStateEpisode } from './chatStateDiagnosticEpisode';

const persistenceWindowMs = 30_000;
interface Episode { cause: string; readonly since: number; readonly conversationId?: string; warned: boolean }
interface Observation { readonly conversationId?: string; readonly causes: ChatStateCauses }

/** Chat state misses stay below WARN until the failure remains present for 30 seconds. */
export function useChatStateDiagnostics(conversationId: string | undefined, causes: ChatStateCauses): void {
  const episodes = useRef(new Map<string, Episode>());
  const observation = useRef<Observation>({ conversationId, causes });
  observation.current = { conversationId, causes };
  const timer = useRef<ReturnType<typeof setTimeout>>();
  const reconcile = useRef<() => void>(() => undefined);

  reconcile.current = () => {
    const now = Date.now();
    const values = observation.current.causes;
    for (const [event, episode] of episodes.current) {
      if (episode.conversationId !== observation.current.conversationId) {
        episodes.current.delete(event);
        continue;
      }
      const update = reconcileChatStateEpisode(episode, values[event] || '', now, persistenceWindowMs);
      if (update.warningCause) reportActiveUIEvent({ level: 'warn', event, cause: update.warningCause,
        ...(episode.conversationId ? { conversation_id: episode.conversationId } : {}),
        fields: { decision: 'persistent_failure', persistence_ms: now - episode.since, operator_action: 'Retry the affected read from its surface.' } });
      if (update.active) {
        continue;
      }
      if (update.recoveredCause) reportActiveUIEvent({ level: 'info', event, cause: update.recoveredCause,
        ...(episode.conversationId ? { conversation_id: episode.conversationId } : {}),
        fields: { decision: 'recovered', persistence_ms: now - episode.since } });
      episodes.current.delete(event);
    }
    for (const [event, value] of Object.entries(values)) {
      const cause = value || '';
      if (!cause || episodes.current.has(event)) continue;
      const episode: Episode = { cause, since: now, conversationId: observation.current.conversationId, warned: false };
      episodes.current.set(event, episode);
      reportActiveUIEvent({ level: 'debug', event, cause, ...(episode.conversationId ? { conversation_id: episode.conversationId } : {}),
        fields: { decision: 'persistence_window', persistence_ms: persistenceWindowMs } });
    }
    if (timer.current !== undefined) clearTimeout(timer.current);
    timer.current = undefined;
    const nextWarning = [...episodes.current.values()].filter((episode) => !episode.warned)
      .reduce((next, episode) => Math.min(next, episode.since + persistenceWindowMs), Number.POSITIVE_INFINITY);
    if (Number.isFinite(nextWarning)) timer.current = setTimeout(() => { timer.current = undefined; reconcile.current(); }, Math.max(0, nextWarning - Date.now()));
  };

  const key = JSON.stringify([conversationId ?? '', causes]);
  useEffect(() => { reconcile.current(); }, [key]);
  useEffect(() => () => { if (timer.current !== undefined) clearTimeout(timer.current); }, []);
}
