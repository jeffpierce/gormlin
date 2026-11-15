import { useEffect, useRef, useState } from 'react';
import type { AlertEvent, AlertsView } from '../bridge/generated/alerts.gen';
import { activationOutcome, type ActivationNotice } from './alertActivation';

type Announce = (level: 'polite' | 'assertive', text: string) => void;

type Handled = { session: string; sequence: number };
const storageKey = 'gormlin.alertActivation.handled';
// The in-memory fallback survives a React remount even if storage is blocked.
let handledInPage: Handled | null = null;
function alreadyHandled(session: string, sequence: number): boolean {
  if (handledInPage?.session === session && handledInPage.sequence >= sequence) return true;
  try {
    const raw = sessionStorage.getItem(storageKey);
    if (raw) {
      const value: unknown = JSON.parse(raw);
      if (typeof value === 'object' && value !== null && 'session' in value && 'sequence' in value
        && typeof value.session === 'string' && typeof value.sequence === 'number') {
        return value.session === session && value.sequence >= sequence;
      }
    }
  } catch { /* Storage is optional; retain the in-page guard. */ }
  return false;
}
function remember(session: string, sequence: number): void {
  handledInPage = { session, sequence };
  try { sessionStorage.setItem(storageKey, JSON.stringify(handledInPage)); } catch { /* In-page guard still applies. */ }
}

/**
 * Acts on each OS notification activation exactly once.
 *
 * The host publishes the activation it resolved on the alerts read projection
 * with a host-session identity and monotonic sequence. The shell remembers what
 * it acted on across remounts and renderer reloads without consuming the host's
 * observation, so another reader can still see it.
 */
export function useAlertActivationRoute(view: AlertsView | null, onOpenEvent: (event: AlertEvent) => void,
  announce: Announce): ActivationNotice | null {
  const [notice, setNotice] = useState<ActivationNotice | null>(null);
  // Older v1 hosts may omit the additive session field. Never persist an
  // unscoped sequence, which could hide a click from a later host.
  const legacyHandled = useRef(0);
  const open = useRef(onOpenEvent);
  open.current = onOpenEvent;
  const say = useRef(announce);
  say.current = announce;

  useEffect(() => {
    if (!view) return;
    const outcome = activationOutcome(view);
    if (!outcome || !view.activation) return;
    const session = view.activation.session_id;
    if (session ? alreadyHandled(session, outcome.sequence) : outcome.sequence <= legacyHandled.current) return;
    if (session) remember(session, outcome.sequence);
    else legacyHandled.current = outcome.sequence;
    if (outcome.kind === 'open') {
      setNotice(null);
      open.current(outcome.event);
      return;
    }
    setNotice(outcome.notice);
    // Assertive: the operator clicked and is waiting to be taken somewhere. The
    // sentence names the event and what happened to its target.
    say.current('assertive', outcome.notice.sentence);
  }, [view]);

  return notice;
}
