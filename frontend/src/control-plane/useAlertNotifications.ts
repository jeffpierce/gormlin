import { useCallback, useEffect, useRef, useState } from 'react';
import { IdleBackoff, observeReply, scheduleIdle } from '../bridge/idleBackoff';
import type { HostClient } from '../bridge/client';
import type { AlertEvent, AlertsView } from '../bridge/generated/alerts.gen';
import { alertPresentation, batchAlertAnnouncement, type AlertAnnouncementLevel, type AlertPresentation } from './alertPresentation';

export interface AlertNotice extends AlertPresentation { readonly event: AlertEvent }
export interface AlertNotifications {
  readonly view: AlertsView | null;
  readonly stale: boolean;
  readonly notice: AlertNotice | null;
  readonly dismiss: () => void;
  readonly refresh: () => Promise<void>;
}
export type AlertNotificationsState = AlertNotifications;
type Announce = (level: AlertAnnouncementLevel, text: string) => void;
export function useAlertNotifications(client: HostClient, enabled: boolean, announce: Announce): AlertNotifications {
  const [view, setView] = useState<AlertsView | null>(null); const [stale, setStale] = useState(true); const [notice, setNotice] = useState<AlertNotice | null>(null);
  const observedOwner = useRef<{ client: HostClient } | null>(null);
  const seen = useRef(new Set<string>()); const baseline = useRef(false); const generation = useRef(0); const inFlight = useRef<{ readonly token: number; readonly promise: Promise<void> } | null>(null);
  const idle = useRef(new IdleBackoff(2000, 10_000));
  const poll = useCallback((): Promise<void> => {
    if (!enabled) return Promise.resolve();
    if (inFlight.current) return inFlight.current.promise;
    const token = generation.current;
    const promise = (async () => {
      try {
      const next = await client.readAlerts();
      if (generation.current !== token) return;
      observeReply(idle.current, next.events);
      const isBaseline = !baseline.current; const fresh = isBaseline ? [] : next.events.filter((event) => !seen.current.has(event.id));
      next.events.forEach((event) => seen.current.add(event.id)); baseline.current = true; observedOwner.current = { client }; setView(next); setStale(false);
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
    } catch {
      // A failed background poll keeps the last observed view, marked stale; the bridge already logged the cause.
      if (generation.current === token) setStale(true);
      }
    })();
    inFlight.current = { token, promise };
    const clear = () => { if (inFlight.current?.promise === promise) inFlight.current = null; };
    void promise.then(clear, clear);
    return promise;
  }, [announce, client, enabled]);
  useEffect(() => {
    generation.current += 1; seen.current = new Set(); baseline.current = false; setView(null); setNotice(null); setStale(true);
    if (!enabled || typeof window === 'undefined') return;
    idle.current.reset(); void poll(); const stop = scheduleIdle(idle.current, () => { void poll(); });
    return () => { generation.current += 1; stop(); };
  }, [enabled, poll]);
  const dismiss = useCallback(() => setNotice(null), []);
  const refresh = useCallback(async () => {
    // An active poll may have read before the preference command committed.
    const pending = inFlight.current;
    if (pending) await pending.promise;
    await poll();
  }, [poll]);
  const currentOwner = enabled && observedOwner.current?.client === client;
  return { view: currentOwner ? view : null, stale: stale || !currentOwner,
    notice: currentOwner ? notice : null, dismiss, refresh };
}
