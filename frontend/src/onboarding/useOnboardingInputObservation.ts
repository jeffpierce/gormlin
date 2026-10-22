import { useEffect } from 'react';
import type { HostClient } from '../bridge/client';
import { createUIEventReporter } from '../diagnostic/uiEvent';

const inputKinds = ['pointerdown', 'pointerup', 'click', 'keydown'] as const;

function targetCategory(target: EventTarget | null): 'button' | 'select' | 'input' | 'other' {
  if (!(target instanceof Element)) return 'other';
  const tag = target.tagName.toLowerCase();
  if (tag === 'button') return 'button';
  if (tag === 'select') return 'select';
  if (tag === 'input') return 'input';
  return 'other';
}

/** Observe whether native onboarding inputs reach the DOM, without retaining input contents. */
export function useOnboardingInputObservation(client: HostClient): void {
  useEffect(() => {
    const reporter = createUIEventReporter((event) => client.uiEvent(event));
    const recentByKind = new Map<string, number[]>();
    const observe = (event: Event) => {
      const now = performance.now();
      const recent = (recentByKind.get(event.type) ?? []).filter((at) => now - at < 1000);
      if (recent.length >= 4) {
        recentByKind.set(event.type, recent);
        return;
      }
      recent.push(now);
      recentByKind.set(event.type, recent);
      reporter.report({
        level: 'debug',
        event: 'onboarding.input',
        surface: 'onboarding',
        fields: { kind: event.type, is_trusted: event.isTrusted, target_category: targetCategory(event.target) },
      });
    };
    for (const kind of inputKinds) document.addEventListener(kind, observe, true);
    return () => {
      for (const kind of inputKinds) document.removeEventListener(kind, observe, true);
      reporter.dispose();
    };
  }, [client]);
}
