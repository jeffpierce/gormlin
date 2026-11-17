import { subscribePushedRead } from '../bridge/stateTopic';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { PolicyParkPage, PolicyParkRuleRequest, PolicyParkView } from '../bridge/generated/policyPark.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { reportBoardReadFailure, reportBoardReadRecovered } from './boardReadFailure';

export interface PolicyParkController {
  readonly page: PolicyParkPage | null;
  readonly after?: string;
  readonly loading: boolean;
  readonly error: string | null;
  readonly mutationError: string | null;
  readonly busy: boolean;
  readonly refresh: () => void;
  readonly more: () => void;
  readonly first: () => void;
  readonly rule: (park: PolicyParkView, command: PolicyParkRuleRequest) => void;
}
const message = (cause: unknown): string => {
  if (typeof cause === 'object' && cause !== null && 'message' in cause
    && typeof cause.message === 'string' && cause.message) return cause.message;
  return 'That ruling did not go through.';
};
export function usePolicyParks(client: HostClient, active: boolean): PolicyParkController {
  const [page, setPage] = useState<PolicyParkPage | null>(null), [after, setAfter] = useState<string>();
  const [loading, setLoading] = useState(false);
  const [mutationError, setMutationError] = useState<string | null>(null), [busy, setBusy] = useState(false);
  const mounted = useRef(true), reading = useRef(false), mutating = useRef(false), refreshQueued = useRef(false);
  const epoch = useRef(0), inspectRef = useRef<() => void>(() => undefined);
  const pageRef = useRef(page); pageRef.current = page;
  const refresh = useCallback(async () => {
    if (!active || reading.current || mutating.current) return;
    reading.current = true; const token = ++epoch.current; setLoading(true);
    try {
      const next = await client.readPolicyParks(after);
      if (mounted.current && token === epoch.current) {
        setPage(next); reportBoardReadRecovered('policy_parks');
      }
    } catch (cause) {
      // A failed read keeps the last observed page and is not drawn; it is logged once per cause and repeats on the next push.
      if (mounted.current && token === epoch.current) reportBoardReadFailure('policy_parks', message(cause));
    }
    finally {
      reading.current = false;
      if (mounted.current && token === epoch.current) setLoading(false);
      if (mounted.current && !mutating.current && (refreshQueued.current || token !== epoch.current)) {
        refreshQueued.current = false; queueMicrotask(() => inspectRef.current());
      }
    }
  }, [active, after, client]);
  inspectRef.current = () => { void refresh(); };
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; epoch.current += 1; }; }, []);
  useEffect(() => {
    setPage(null);
    if (!active) return;
    // A parked request is a held usage attempt and raises an alert; either moving can change the page.
    const stop = subscribePushedRead(client, ['usage', 'alerts'], async () => { inspectRef.current(); }, { minGapMs: 500 });
    return () => { stop(); epoch.current += 1; };
  }, [active, after, client]);
  // One ruling at a time. A ruling that failed, or whose answer never came, locks nothing: the person sees why once and
  // every ruling stays available; the park leaving the list is what the earlier ruling did.
  const rule = useCallback(async (park: PolicyParkView, command: PolicyParkRuleRequest) => {
    if (!active || mutating.current) return;
    mutating.current = true; epoch.current += 1; setBusy(true); setMutationError(null);
    try {
      await client.rulePolicyPark(command);
      if (!mounted.current) return;
      setMutationError(null);
    } catch (cause) {
      reportActiveUIEvent({ level: 'warn', event: 'board.ceiling_ruling.failed', surface: 'board', cause: message(cause), fields: { park_id: park.park_id } });
      if (mounted.current) setMutationError(message(cause));
    } finally {
      mutating.current = false;
      if (mounted.current) {
        setBusy(false);
        if (reading.current) refreshQueued.current = true;
        else queueMicrotask(() => inspectRef.current());
      }
    }
  }, [active, client]);
  const more = useCallback(() => {
    if (!page?.has_more || !page.items.length || busy) return;
    setAfter(page.items[page.items.length - 1].park_id); setPage(null);
  }, [busy, page]);
  const first = useCallback(() => {
    if (busy || after === undefined) return;
    setAfter(undefined); setPage(null);
  }, [after, busy]);
  return { page, after, loading, error: null, mutationError, busy, refresh: () => { void refresh(); }, more, first,
    rule: (park, command) => { void rule(park, command); } };
}
