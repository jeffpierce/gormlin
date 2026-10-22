import { useEffect, useRef } from 'react';
import type { HostClient } from '../bridge/client';
import type { EffortResolution } from './composerChipState';
import type { ThinkingResolution } from './thinkingChoices';

const effortSourceName: Record<EffortResolution['source'], string> = {
  chat: 'chat_override', agent: 'agent_default', admin: 'admin_default', model: 'advertised_default',
  fallback: 'fallback_level', none: 'no_effort_control',
};

/**
 * Emits composer.effort_resolved on ui.events once per distinct resolution, only while ui.events debug is selected.
 * Ollama routes report their thinking resolution; every other route reports its effort resolution, with the same fields.
 */
export function useComposerEffortEvent(client: HostClient, debug: boolean, modelId: string, resolution: ThinkingResolution | null,
  effort: EffortResolution | null = null): void {
  const last = useRef('');
  useEffect(() => {
    const fields = resolution !== null
      ? { model: modelId, advertised: resolution.advertised.join(','),
        selected: resolution.source === 'no_thinking' || resolution.source === 'no_selectable_values' || resolution.source === 'facts_unavailable' ? '' : resolution.selected,
        source: resolution.source, basis: 'provider' }
      : effort !== null
        ? { model: modelId, advertised: effort.advertised.levels.join(','), selected: effort.selected, source: effortSourceName[effort.source], basis: effort.basis }
        : null;
    if (!debug || fields === null) { last.current = ''; return; }
    const digest = JSON.stringify(fields);
    if (digest === last.current) return;
    last.current = digest;
    void client.uiEvent({ level: 'debug', event: 'composer.effort_resolved', surface: 'chat', fields }).catch(() => undefined);
  }, [client, debug, modelId, resolution, effort]);
}
