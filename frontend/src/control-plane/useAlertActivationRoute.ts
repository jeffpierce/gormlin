import { useEffect, useRef, useState } from 'react';
import type { AlertEvent, AlertsView } from '../bridge/alertsWire';
import { activationOutcome, type ActivationNotice } from './alertActivation';

type Announce = (level: 'polite' | 'assertive', text: string) => void;

const words: Record<ActivationNotice['target'], string> = {
  settled: 'completed', replaced: 'stale', unavailable: 'unavailable',
};

/**
 * Acts on each OS notification activation exactly once.
 *
 * The host publishes the activation it resolved on the alerts read projection
 * with a monotonic sequence, and this hook remembers the last sequence it acted
 * on. Sequence, not consumption, is what makes it once-only: the host never
 * mutates its own state on a read, so a second reader or a re-poll cannot lose
 * the activation, and a refresh cannot replay it.
 *
 * A new principal or a new client is a new observation: the retained sequence is
 * dropped with the notice, rather than suppressing the first activation of the
 * new owner.
 */
export function useAlertActivationRoute(view: AlertsView | null, onOpenEvent: (event: AlertEvent) => void,
  announce: Announce, ownerKey?: string): ActivationNotice | null {
  const [notice, setNotice] = useState<ActivationNotice | null>(null);
  const handled = useRef(0);
  const open = useRef(onOpenEvent);
  open.current = onOpenEvent;
  const say = useRef(announce);
  say.current = announce;

  useEffect(() => {
    handled.current = 0;
    setNotice(null);
  }, [ownerKey]);

  useEffect(() => {
    if (!view) return;
    const outcome = activationOutcome(view);
    if (!outcome || outcome.sequence <= handled.current) return;
    handled.current = outcome.sequence;
    if (outcome.kind === 'open') {
      setNotice(null);
      open.current(outcome.event);
      return;
    }
    setNotice(outcome.notice);
    // Assertive: the operator clicked and is waiting to be taken somewhere. The
    // word is the state; the identity names the exact target that moved.
    say.current('assertive', `Notification target ${words[outcome.notice.target]}. ${outcome.notice.identity}.`);
  }, [view]);

  return notice;
}
