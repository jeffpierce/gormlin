import type { StateTopic } from '../bridge/generated/stateChanged.gen';

/** Why the page reads a run's artifact catalog. */
export type ArtifactReadReason = 'opened' | 'pushed' | 'focus' | 'refresh' | 'command';

/**
 * The host's change markers that can move a run's artifact catalog: 'dag' (the run and its publications,
 * its review changesets and actions, its transition-log exports, its retained evidence) and 'jobs' (the
 * output of its command jobs). A push reads the catalog once; an unchanged run answers from the catalog
 * the host already built.
 */
export const ARTIFACT_TOPICS: readonly StateTopic[] = ['dag', 'jobs'];

/** Pushes that arrive within this long of the last pushed read share one read. */
export const PUSHED_READ_GAP_MS = 1000;

/** A window focus reads only when no read observed the working tree within this long. */
export const FOCUS_READ_GAP_MS = 5000;

/**
 * Whether a read asks the host to observe the working tree again. The working tree is the one source that
 * publishes no change, so every read the person can have caused by changing files outside Gormlin asks for
 * it: opening the view, coming back to the window, Refresh, and an artifact command. A pushed read does not.
 */
export function observesWorkingTree(reason: ArtifactReadReason): boolean {
  return reason !== 'pushed';
}

/** Whether a window focus reads: the catalog is on screen and no working-tree read ran within the gap. */
export function focusReadDue(showing: boolean, lastTreeReadAt: number, now: number): boolean {
  return showing && (lastTreeReadAt === 0 || now - lastTreeReadAt >= FOCUS_READ_GAP_MS);
}
