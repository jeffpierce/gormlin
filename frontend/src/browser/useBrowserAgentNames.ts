import { useCallback, useEffect, useSyncExternalStore } from 'react';
import { pageHostClient } from '../bridge/client';
import { createPushedReadController } from '../bridge/stateTopic';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/**
 * Standing agents' display names, read from the host's configuration, which
 * owns them. One process-local store serves every browser surface: it reads the
 * configuration when an agent id is asked for that no read has named yet, so a
 * newly added agent is named on its first appearance. An id with no name read
 * stays unnamed; callers then use their own wording and never show the id.
 */
let names: ReadonlyMap<string, string> = new Map();
const asked = new Set<string>();
const listeners = new Set<() => void>();
let reading: Promise<void> | null = null;
let askedSinceRead = false;

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}
const snapshot = (): ReadonlyMap<string, string> => names;

function read(reason: string): void {
  if (reading !== null) { askedSinceRead = true; return; }
  askedSinceRead = false;
  reading = pageHostClient().readConfig().then((config) => {
    const next = new Map<string, string>();
    for (const agent of config.standing_agents) if (agent.display_name.trim() !== '') next.set(agent.standing_agent_id, agent.display_name.trim());
    names = next;
    listeners.forEach((listener) => listener());
    reportActiveUIEvent({ level: 'debug', event: 'browser.agent_names.read', surface: 'browser',
      fields: { reason, config_revision: config.revision, named: next.size, asked: asked.size, unnamed: [...asked].filter((id) => !next.has(id)).length } });
  }).catch((cause: unknown) => {
    reportActiveUIEvent({ level: 'warn', event: 'browser.agent_names.unavailable', surface: 'browser',
      cause: cause instanceof Error ? cause.message : 'configuration read failed', fields: { reason, effect: 'agents_shown_without_names' } });
  }).finally(() => {
    reading = null;
    if (askedSinceRead) read('agent_asked_during_read');
  });
}

/** The display name for each standing-agent id in ids, asked for as those ids appear. */
export function useBrowserAgentNames(ids: readonly string[]): (id: string | undefined) => string | undefined {
  const current = useSyncExternalStore(subscribe, snapshot, snapshot);
  const key = [...new Set(ids.filter((id) => id !== ''))].sort().join('\n');
  useEffect(() => {
    const unseen = key === '' ? [] : key.split('\n').filter((id) => !asked.has(id));
    if (unseen.length === 0) return;
    unseen.forEach((id) => asked.add(id));
    read('agent_not_yet_named');
  }, [key]);
  // A rename or a new agent applied from any surface arrives as a config revision.
  const named = key !== '';
  useEffect(() => named ? createPushedReadController(pageHostClient(), 'config', async () => read('config_pushed'), { initialRead: false }).dispose : undefined, [named]);
  return useCallback((id: string | undefined) => (id === undefined ? undefined : current.get(id)), [current]);
}
