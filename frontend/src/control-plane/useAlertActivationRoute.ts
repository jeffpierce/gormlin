import { useEffect, useRef, useState } from 'react';
import type { AlertEvent, AlertsView } from '../bridge/generated/alerts.gen';
import { activationOutcome, type ActivationNotice } from './alertActivation';

type Announce = (level: 'polite' | 'assertive', text: string) => void;

/**
 * Acts on each OS notification activation exactly once.
 *
 * The host publishes the activation it resolved on the alerts read projection
 * with a monotonic sequence, and this hook remembers the last sequence it acted
 * on. Sequence, not consumption, is what makes it once-only: the host never
 * mutates its own state on a read, so a second reader or a re-poll cannot lose
 * the activation, and a refresh cannot replay it.
 */
export function useAlertActivationRoute(view: AlertsView | null, onOpenEvent: (event: AlertEvent) => void,
  announce: Announce): ActivationNotice | null {
  const [notice, setNotice] = useState<ActivationNotice | null>(null);
  const handled = useRef(0);
  const open = useRef(onOpenEvent);
  open.current = onOpenEvent;
  const say = useRef(announce);
  say.current = announce;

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
    // sentence names the event and what happened to its target.
    say.current('assertive', outcome.notice.sentence);
  }, [view]);

  return notice;
}
