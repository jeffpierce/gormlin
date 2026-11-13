import { subscribePushedRead } from '../bridge/stateTopic';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { PolicyParkPage, PolicyParkRuleRequest, PolicyParkRulingReceipt, PolicyParkView } from '../bridge/generated/policyPark.gen';

export interface PolicyParkController {
  readonly page: PolicyParkPage | null;
  readonly after?: string;
  readonly loading: boolean;
  readonly error: string | null;
  readonly mutationError: string | null;
  readonly busy: boolean;
  readonly retained: { readonly command: PolicyParkRuleRequest; readonly park: PolicyParkView } | null;
  readonly refresh: () => void;
  readonly more: () => void;
  readonly first: () => void;
  readonly rule: (park: PolicyParkView, command: PolicyParkRuleRequest) => void;
  readonly retry: () => void;
}
const message = (cause: unknown): string => {
  if (typeof cause === 'object' && cause !== null && 'message' in cause
    && typeof cause.message === 'string' && cause.message) return cause.message;
  return 'The policy park host reply was unavailable.';
};
const definitiveCodes = new Set(['ERR-PROTOCOL-UNQUALIFIED', 'ERR-CONVERSATION-ACTION-CONFLICT', 'ERR-CONVERSATION-BUSY', 'ERR-CONFIG-STALE', 'ERR-CONFIG-INVALID', 'ERR-CONFIG-COMMAND-CONFLICT', 'ERR-REQUEST-LIMIT', 'ERR-TIME-LIMIT']);
const unanswered = (cause: unknown): boolean => {
  if (typeof cause !== 'object' || cause === null || Array.isArray(cause)) return true;
  const code = (cause as Record<string, unknown>).code;
  return typeof code !== 'string' || !definitiveCodes.has(code);
};
export function usePolicyParks(client: HostClient, active: boolean): PolicyParkController {
  const [page, setPage] = useState<PolicyParkPage | null>(null), [after, setAfter] = useState<string>();
  const [loading, setLoading] = useState(false), [error, setError] = useState<string | null>(null);
  const [mutationError, setMutationError] = useState<string | null>(null), [busy, setBusy] = useState(false);
  const [retained, setRetained] = useState<PolicyParkController['retained']>(null);
  const mounted = useRef(true), reading = useRef(false), mutating = useRef(false), refreshQueued = useRef(false);
  const epoch = useRef(0), inspectRef = useRef<() => void>(() => undefined);
  const pageRef = useRef(page); pageRef.current = page;
  const refresh = useCallback(async () => {
    if (!active || reading.current || mutating.current) return;
    reading.current = true; const token = ++epoch.current; setLoading(true);
    try { const next = await client.readPolicyParks(after); if (mounted.current && token === epoch.current) { setPage(next); setError(null); } }
    catch (cause) {
      // A failed read keeps the last observed page; with no page observed yet the failure is shown.
      if (mounted.current && token === epoch.current && pageRef.current === null) setError(`Parked requests could not be read. ${message(cause)}`);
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
    setPage(null); setError(null);
    if (!active) return;
    // A parked request is a held usage attempt and raises an alert; either moving can change the page.
    const stop = subscribePushedRead(client, ['usage', 'alerts'], async () => { inspectRef.current(); }, { minGapMs: 500 });
    return () => { stop(); epoch.current += 1; };
  }, [active, after, client]);
  const rule = useCallback(async (park: PolicyParkView, command: PolicyParkRuleRequest, replay = false) => {
    if (!active || mutating.current || (!replay && retained !== null)) return;
    mutating.current = true; epoch.current += 1; setBusy(true); setMutationError(null);
    if (!replay) setRetained({ command, park });
    try {
      const receipt: PolicyParkRulingReceipt = await client.rulePolicyPark(command);
      if (!mounted.current) return;
      setRetained(null); setMutationError(null);
    } catch (cause) {
      if (mounted.current) { if (!unanswered(cause)) setRetained(null); setMutationError(message(cause)); }
    } finally {
      mutating.current = false;
      if (mounted.current) {
        setBusy(false);
        if (reading.current) refreshQueued.current = true;
        else queueMicrotask(() => inspectRef.current());
      }
    }
  }, [active, client, retained]);
  const retry = useCallback(() => { if (retained) void rule(retained.park, retained.command, true); }, [retained, rule]);
  const more = useCallback(() => {
    if (!page?.has_more || !page.items.length || busy || retained) return;
    setAfter(page.items[page.items.length - 1].park_id); setPage(null);
  }, [busy, page, retained]);
  const first = useCallback(() => {
    if (busy || retained || after === undefined) return;
    setAfter(undefined); setPage(null);
  }, [after, busy, retained]);
  return { page, after, loading, error, mutationError, busy, retained, refresh: () => { void refresh(); }, more, first,
    rule: (park, command) => { void rule(park, command); }, retry };
}
