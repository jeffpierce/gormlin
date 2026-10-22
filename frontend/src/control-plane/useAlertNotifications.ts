import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { AlertEvent, AlertsView } from '../bridge/alertsWire';
import { alertPresentation, batchAlertAnnouncement, type AlertAnnouncementLevel, type AlertPresentation } from './alertPresentation';

export interface AlertNotice extends AlertPresentation { readonly event: AlertEvent }
export interface AlertNotifications {
  readonly view: AlertsView | null;
  readonly error: string | null;
  readonly stale: boolean;
  readonly notice: AlertNotice | null;
  readonly dismiss: () => void;
  readonly refresh: () => Promise<void>;
}
export type AlertNotificationsState = AlertNotifications;
type Announce = (level: AlertAnnouncementLevel, text: string) => void;
const readableError = (cause: unknown): string => {
  if (cause instanceof Error && cause.message) return cause.message;
  if (typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string') return cause.message;
  return 'Alert notifications are unavailable. Refresh to check the host state.';
};

export function useAlertNotifications(client: HostClient, enabled: boolean, principalId: string | undefined, announce: Announce): AlertNotifications {
  const [view, setView] = useState<AlertsView | null>(null); const [error, setError] = useState<string | null>(null); const [stale, setStale] = useState(true); const [notice, setNotice] = useState<AlertNotice | null>(null);
  const observedOwner = useRef<{ client: HostClient; principalId: string } | null>(null);
  const seen = useRef(new Set<string>()); const baseline = useRef(false); const generation = useRef(0); const inFlight = useRef<{ readonly token: number; readonly promise: Promise<void> } | null>(null); const principal = useRef(principalId); principal.current = principalId;
  const poll = useCallback((): Promise<void> => {
    if (!enabled || !principalId) return Promise.resolve();
    if (inFlight.current) return inFlight.current.promise;
    const token = generation.current;
    const promise = (async () => {
      try {
      const next = await client.readAlerts();
      if (generation.current !== token || principal.current !== principalId) return;
      const isBaseline = !baseline.current; const fresh = isBaseline ? [] : next.events.filter((event) => !seen.current.has(event.id));
      next.events.forEach((event) => seen.current.add(event.id)); baseline.current = true; observedOwner.current = { client, principalId }; setView(next); setStale(false); setError(null);
      setNotice((current) => {
        if (!current) return null;
        if (!next.preferences.some((pref) => pref.event_kind === current.event.event_kind && pref.channel === 'in_app' && pref.enabled)) return null;
        if (current.event.policy_park_id && !next.events.some((event) => event.policy_park_id === current.event.policy_park_id)) return null;
        return current;
      });
      if (isBaseline || !next.channels.some((channel) => channel.channel === 'in_app' && channel.supported)) return;
      const enabledEvents = fresh.filter((event) => next.preferences.some((pref) => pref.event_kind === event.event_kind && pref.channel === 'in_app' && pref.enabled));
      if (enabledEvents.length === 0) return;
      const latest = enabledEvents.find((event) => alertPresentation(event).level === 'assertive') ?? enabledEvents[0]; const presentation = alertPresentation(latest); setNotice({ event: latest, ...presentation }); const batch = batchAlertAnnouncement(enabledEvents); announce(batch.level, batch.text);
    } catch (cause) {
      if (generation.current === token && principal.current === principalId) { setStale(true); setError(readableError(cause)); }
      }
    })();
    inFlight.current = { token, promise };
    const clear = () => { if (inFlight.current?.promise === promise) inFlight.current = null; };
    void promise.then(clear, clear);
    return promise;
  }, [announce, client, enabled, principalId]);
  useEffect(() => {
    generation.current += 1; seen.current = new Set(); baseline.current = false; setView(null); setNotice(null); setError(null); setStale(true);
    if (!enabled || !principalId || typeof window === 'undefined') return;
    void poll(); const timer = window.setInterval(() => { void poll(); }, 2000);
    return () => { generation.current += 1; window.clearInterval(timer); };
  }, [enabled, poll, principalId]);
  const dismiss = useCallback(() => setNotice(null), []);
  const refresh = useCallback(async () => {
    // An active poll may have read before the preference command committed.
    const pending = inFlight.current;
    if (pending) await pending.promise;
    await poll();
  }, [poll]);
  const currentOwner = enabled && observedOwner.current?.client === client && observedOwner.current?.principalId === principalId;
  return { view: currentOwner ? view : null, error, stale: stale || !currentOwner,
    notice: currentOwner ? notice : null, dismiss, refresh };
}
