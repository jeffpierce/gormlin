import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ComputerUseState } from '../bridge/computerUseClient';
import './ComputerUseStatus.css';

type Announce = (level: 'polite' | 'assertive', text: string) => void;

function statusText(state: ComputerUseState): string {
  if (state.status === 'idle') return 'Computer use is off';
  if (state.status === 'stopping') return 'Stopping computer use';
  if (state.status === 'stopped') return 'Computer use stopped';
  if (state.status === 'failed') return 'Computer use failed';
  return state.mode === 'pointer' ? 'Gormlin is controlling mouse and keyboard' : 'Gormlin is using Windows UI automation';
}

function isStaleState(next: ComputerUseState, current: ComputerUseState | null): boolean {
  if (current === null) return false;
  if (next.generation < current.generation) return true;
  if (next.generation !== current.generation || next.session_id !== current.session_id) return false;
  const currentTerminal = current.status === 'stopped' || current.status === 'failed';
  return (current.status === 'stopping' || currentTerminal) && next.status === 'active'
    || currentTerminal && next.status === 'stopping';
}

export function ComputerUseStatus({ client, enabled, announce }: {
  readonly client: HostClient;
  readonly enabled: boolean;
  readonly announce: Announce;
}) {
  const [state, setState] = useState<ComputerUseState | null>(null);
  const [stopError, setStopError] = useState<string | null>(null);
  const previous = useRef<ComputerUseState | null>(null);
  const announceRef = useRef(announce);
  const inFlight = useRef(false);
  const stopInFlight = useRef(false);
  const lastStatusError = useRef<string | null>(null);
  useEffect(() => { announceRef.current = announce; }, [announce]);

  const refresh = useCallback(async () => {
    if (!enabled || inFlight.current) return;
    inFlight.current = true;
    try {
      const next = await client.computerUseStatus();
      const before = previous.current;
      if (isStaleState(next, before)) return;
      setState(next);
      lastStatusError.current = null;
      setStopError(null);
      if (before === null && next.status === 'active') {
        announceRef.current('polite', `${statusText(next)}${next.target ? `: ${next.target}` : '.'}`);
      } else if (before === null && next.status === 'failed') {
        announceRef.current('assertive', `${statusText(next)}${next.reason ? `: ${next.reason}` : '.'}`);
      } else if (before !== null && before.status !== next.status) {
        const level = next.status === 'stopped' || next.status === 'failed' ? 'assertive' : 'polite';
        announceRef.current(level, `${statusText(next)}${next.target ? `: ${next.target}` : '.'}`);
      } else if (before?.status === 'active' && before.mode !== next.mode) {
        announceRef.current('assertive', next.mode === 'pointer'
          ? 'Gormlin now controls mouse and keyboard.' : 'Gormlin returned to Windows UI automation.');
      }
      previous.current = next;
    } catch (error) {
      if (state?.status === 'active' || state?.status === 'stopping') {
        const message = error instanceof Error ? error.message : 'Computer-use status is unavailable.';
        setStopError(message);
        if (lastStatusError.current !== message) announceRef.current('assertive', message);
        lastStatusError.current = message;
      }
    } finally {
      inFlight.current = false;
    }
  }, [client, enabled, state?.status]);

  useEffect(() => {
    if (!enabled) return;
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    const poll = async () => {
      await refresh();
      if (stopped) return;
      const active = state?.status === 'active' || state?.status === 'stopping';
      timer = setTimeout(poll, active ? 750 : 2500);
    };
    void poll();
    return () => { stopped = true; clearTimeout(timer); };
  }, [enabled, refresh, state?.status]);

  const stop = useCallback(async () => {
    if (state === null || !state.can_stop || stopInFlight.current) return false;
    stopInFlight.current = true;
    setStopError(null);
    try {
      const next = await client.computerUseStop();
      const accepted = !isStaleState(next, previous.current);
      if (accepted) {
        setState(next);
        previous.current = next;
      }
      announceRef.current('assertive', accepted && next.status === 'stopped'
        ? 'Computer use stopped.' : 'Computer-use Stop was sent.');
      return true;
    } catch (error) {
      const message = error instanceof Error ? error.message : 'Computer use could not be stopped.';
      setStopError(message);
      announceRef.current('assertive', message);
      return false;
    } finally {
      stopInFlight.current = false;
    }
  }, [client, state]);

  if (state === null || !state.supported) return null;
  const active = state.status === 'active' || state.status === 'stopping';
  const mode = state.mode === 'pointer' ? 'Pointer control' : state.mode === 'automation' ? 'UI automation' : '';
  return <section className={`computerUseStatus${state.status === 'failed' ? ' computerUseStatus--failed' : ''}`}
    aria-label="Windows computer-use mode" data-computer-use-status={state.status} data-computer-use-mode={state.mode}>
    <div className="computerUseStatus__copy">
      <strong>{statusText(state)}</strong>
      {mode && <span>{mode}</span>}
      {state.owner.agent_id && <span>Agent {state.owner.agent_id}</span>}
      {state.target && <span>Target: {state.target}</span>}
      {state.action && active && <span>Current action: {state.action}</span>}
      {stopError && <span className="computerUseStatus__error">{stopError}</span>}
      {active && <span className="computerUseStatus__hint">Stop or press Esc</span>}
    </div>
    {active && state.can_stop && <button type="button" className="computerUseStatus__stop target-size" onClick={() => { void stop(); }}>
      Stop <kbd>Esc</kbd>
    </button>}
    {!active && state.status === 'failed' && state.reason && <span className="computerUseStatus__error">{state.reason}</span>}
  </section>;
}
