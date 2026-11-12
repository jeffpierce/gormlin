import { useCallback, useEffect, useRef, useState } from 'react';

export interface WindowChoiceMutation {
  readonly busy: boolean;
  readonly error: string | null;
  readonly apply: (value: 'price_line' | 'full') => void;
}

/** Sends one window choice at a time; the shown choice always comes from the host's conversation state. */
export function useWindowChoiceMutation(setWindow: (value: 'price_line' | 'full') => Promise<unknown>, conversationId: string,
  describe: (value: 'price_line' | 'full') => string, announce: (priority: 'assertive' | 'polite', message: string) => void): WindowChoiceMutation {
  const [state, setState] = useState({ conversationId, busy: false, error: null as string | null });
  const epoch = useRef(0);
  const inFlight = useRef(false);
  useEffect(() => { epoch.current += 1; inFlight.current = false; setState({ conversationId, busy: false, error: null }); }, [conversationId]);

  const apply = useCallback((value: 'price_line' | 'full') => {
    if (inFlight.current) return;
    inFlight.current = true;
    const startedAt = epoch.current;
    setState({ conversationId, busy: true, error: null });
    void setWindow(value)
      .then(() => { if (epoch.current === startedAt) announce('polite', describe(value)); })
      .catch((cause) => {
        const text = cause instanceof Error ? cause.message : 'The context window choice could not be saved.';
        if (epoch.current === startedAt) { setState({ conversationId, busy: true, error: text }); announce('assertive', text); }
      })
      .finally(() => { if (epoch.current === startedAt) { inFlight.current = false; setState((current) => ({ ...current, busy: false })); } });
  }, [announce, conversationId, describe, setWindow]);

  return { busy: state.conversationId === conversationId && state.busy,
    error: state.conversationId === conversationId ? state.error : null, apply };
}
