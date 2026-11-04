import { useEffect, useRef, useState } from 'react';
import { IdleBackoff, observeReply } from '../bridge/idleBackoff';
import type { HostClient } from '../bridge/client';
import type { HostDiagnosticsReply } from '../bridge/generated/hostDiagnostics.gen';

const SEEN_EVENT = 'gormlin:diagnostics-seen';
const seenKey = (session: string) => `gormlin.diag.seen.${session}`;

function storedSeen(session: string): number {
  try {
    const value = Number(localStorage.getItem(seenKey(session)) ?? 0);
    return Number.isSafeInteger(value) && value >= 0 ? value : 0;
  } catch { return 0; /* storage can be disabled */ }
}

/**
 * Host problems recorded this session that the operator has not seen in
 * Admin > Diagnostics. Several views share one cursor: the Diagnostics view
 * marks everything through newest_seq as seen, and every other observer
 * (the Admin rail badge, the top bar's host-problem chip) re-reads it.
 */
export function useRecentProblems(client: HostClient, active: boolean) {
  const [reply, setReply] = useState<HostDiagnosticsReply | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [unseen, setUnseen] = useState(0);
  const [unseenWarnings, setUnseenWarnings] = useState(0);
  const seen = useRef<{ session: string; seq: number } | null>(null);
  useEffect(() => {
    let live = true; let timer: ReturnType<typeof setTimeout> | undefined; const idle = new IdleBackoff(10_000, 30_000);
    let inFlight = false; let again = false;
    const poll = async () => {
      if (inFlight) { again = true; return; }
      inFlight = true;
      if (timer) { clearTimeout(timer); timer = undefined; }
      try {
        const cursor = seen.current ? Math.max(seen.current.seq, storedSeen(seen.current.session)) : 0;
        let result = await client.hostDiagnostics({ after_seq: 0, limit: active ? 200 : 0, count_errors_after_seq: cursor });
        if (!live) return;
        if (!seen.current || seen.current.session !== result.session_id) {
          seen.current = { session: result.session_id, seq: storedSeen(result.session_id) };
          if (!active && seen.current.seq > 0) result = await client.hostDiagnostics({ after_seq: 0, limit: 0, count_errors_after_seq: seen.current.seq });
        } else seen.current = { ...seen.current, seq: cursor };
        if (!live) return;
        if (active) {
          const through = result.recent.newest_seq;
          const advanced = through > seen.current.seq;
          seen.current = { session: result.session_id, seq: through };
          try { localStorage.setItem(seenKey(result.session_id), String(through)); } catch { /* storage can be disabled */ }
          if (advanced) window.dispatchEvent(new Event(SEEN_EVENT));
          setUnseen(0); setUnseenWarnings(0);
        } else { setUnseen(result.recent.errors_after); setUnseenWarnings(result.recent.warnings_after); }
        observeReply(idle, [result.recent.newest_seq, result.recent.errors_after, result.recent.warnings_after]); setReply(result); setError(null);
      } catch (cause) { if (live) setError(cause instanceof Error ? cause.message : 'Host diagnostics could not be read.'); }
      finally { inFlight = false; }
      if (live) timer = setTimeout(() => void poll(), again ? 0 : active ? 2000 : idle.delayMs());
      again = false;
    };
    const onSeen = () => { if (!active) void poll(); };
    window.addEventListener(SEEN_EVENT, onSeen);
    void poll();
    return () => { live = false; window.removeEventListener(SEEN_EVENT, onSeen); if (timer) clearTimeout(timer); };
  }, [client, active]);
  return { reply, error, unseen, unseenWarnings };
}
