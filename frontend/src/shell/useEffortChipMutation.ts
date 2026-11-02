import { useCallback, useEffect, useRef, useState } from 'react';
import { effortLevelLabel } from '../bridge/modelCapabilities';

export interface EffortChipMutation {
  readonly busy: boolean;
  readonly error: string | null;
  readonly apply: (nextLevel: string) => void;
}

/** Saves a chat-scoped effort override; the empty value explicitly inherits. */
export function useEffortChipMutation(setEffort: (effort: string) => Promise<unknown>, conversationId: string, announce: (priority: 'assertive' | 'polite', message: string) => void): EffortChipMutation {
  const [state, setState] = useState({ conversationId, busy: false, error: null as string | null });
  const epoch = useRef(0);
  useEffect(() => { epoch.current += 1; setState({ conversationId, busy: false, error: null }); }, [conversationId]);

  const apply = useCallback((nextLevel: string) => {
    const startedAt = epoch.current;
    setState({ conversationId, busy: true, error: null });
    void setEffort(nextLevel)
      .then(() => { if (epoch.current === startedAt) announce('polite', `Thinking effort: ${nextLevel === '' ? 'inherited' : effortLevelLabel(nextLevel)}`); })
      .catch((cause) => { if (epoch.current === startedAt) setState({ conversationId, busy: true, error: cause instanceof Error ? cause.message : 'Effort could not be applied.' }); })
      .finally(() => { if (epoch.current === startedAt) setState((current) => ({ ...current, busy: false })); });
  }, [announce, setEffort, conversationId]);

  return { busy: state.conversationId === conversationId && state.busy,
    error: state.conversationId === conversationId ? state.error : null, apply };
}
