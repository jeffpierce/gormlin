import type { ReactElement } from 'react';
import type { AlertBadgeObservation } from '../bridge/generated/alerts.gen';
import './StageTabBadge.css';

/** What the Board tab's compact badge shows: a ceiling stop is "!", otherwise
 * the count of things waiting on the operator, else nothing. An unobserved
 * badge shows nothing here; the Admin badge preview owns the "?" state. */
export function boardBadgeText(badge: AlertBadgeObservation | undefined): { readonly text: string; readonly stopped: boolean; readonly speech: string } | undefined {
  if (badge?.observed !== true) return undefined;
  if (badge.ceiling_stopped) return { text: '!', stopped: true, speech: 'dispatch stopped at a ceiling' };
  if (badge.waiting_count > 0) return { text: String(badge.waiting_count), stopped: false, speech: `${badge.waiting_count} waiting on you` };
  return undefined;
}

/** The Artifacts tab's badge: how many artifacts arrived while it was not in front. */
export function artifactsBadgeText(count: number | undefined): ReturnType<typeof boardBadgeText> {
  if (count === undefined || count <= 0) return undefined;
  return { text: count > 9 ? '9+' : String(count), stopped: false, speech: count === 1 ? '1 new artifact' : `${count} new artifacts` };
}

export function StageTabBadge({ badge }: { readonly badge: ReturnType<typeof boardBadgeText> }): ReactElement | null {
  if (badge === undefined) return null;
  return <>
    <span className={`stage-tab__badge${badge.stopped ? ' is-ceiling' : ''}`} aria-hidden="true">{badge.text}</span>
    <span className="gormlin-visually-hidden">, {badge.speech}</span>
  </>;
}
