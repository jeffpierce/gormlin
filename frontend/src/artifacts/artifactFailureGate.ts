import type { UISurface } from '../bridge/uiEventClient';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/**
 * Preview failures are logged per cause as one outage, not once per card: every failure is a DEBUG line with its
 * identity; the WARN comes once per outage, after 3 failures of the same cause, or 2 or more over 30 s, with nothing drawn since. A successful draw ends the outage (INFO `artifact.render_recovered` if a WARN was out).
 */
export const OUTAGE_FAILURES = 3;
export const OUTAGE_MS = 30_000;

interface Outage { count: number; first: number; warned: boolean; artifacts: Set<string>; last: Record<string, string | number | boolean | null>; surface: UISurface }
const outages = new Map<string, Outage>();

function warn(cause: string, outage: Outage, reason: 'failures' | 'duration'): void {
  if (outage.warned) return;
  outage.warned = true;
  reportActiveUIEvent({ level: 'warn', event: 'artifact.render_failed', surface: outage.surface, cause,
    fields: { ...outage.last, outage_failures: outage.count, outage_artifacts: outage.artifacts.size, outage_ms: Date.now() - outage.first, warned_after: reason } });
}

/** One preview failure. Returns nothing; the caller keeps its own on-screen message and Download. */
export function reportRenderFailure(cause: string, surface: UISurface, fields: Record<string, string | number | boolean | null>): void {
  const now = Date.now();
  let outage = outages.get(cause);
  if (!outage) {
    outage = { count: 0, first: now, warned: false, artifacts: new Set(), last: fields, surface };
    outages.set(cause, outage);
  }
  const held = outage;
  held.count += 1; held.last = fields; held.surface = surface;
  held.artifacts.add(`${String(fields.digest ?? fields.id ?? '')}:${String(fields.version ?? '')}`);
  reportActiveUIEvent({ level: 'debug', event: 'artifact.render_failed', surface, cause, fields: { ...fields, outage_failures: held.count, outage_warned: held.warned } });
  if (held.warned) return;
  // The same rule as the host's engine tracker (artifactsvc/outage.go): 3 in a row, or 2+ over 30 s. A lone failure is the file's.
  if (held.count >= OUTAGE_FAILURES) warn(cause, held, 'failures');
  else if (held.count >= 2 && now - held.first >= OUTAGE_MS) warn(cause, held, 'duration');
}
/** A preview was drawn: every open outage is over. */
export function reportRenderOk(): void {
  if (outages.size === 0) return;
  for (const [cause, outage] of outages) {
    if (outage.warned) reportActiveUIEvent({ level: 'info', event: 'artifact.render_recovered', surface: outage.surface, cause,
      fields: { outage_failures: outage.count, outage_artifacts: outage.artifacts.size, outage_ms: Date.now() - outage.first } });
  }
  outages.clear();
}

/** Test seam: forget every outage and pending timer. */
export function resetRenderFailureGate(): void {
  outages.clear();
}
