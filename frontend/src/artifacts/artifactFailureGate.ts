import type { UISurface } from '../bridge/uiEventClient';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/**
 * Preview failures are logged per cause as one outage, not once per card: every failure is a DEBUG line with its
 * identity; the WARN comes once per outage, after 3 failures of the same cause, or 2 or more over 30 s, with nothing drawn since.
 * A success ends only the outage it proves fixed (INFO `artifact.render_recovered` if a WARN was out): the host answering a
 * preview or list request ends a `preview` or `list` outage; an image or media element loading ends the `draw` outage of its own
 * cause. A preview arriving says nothing about whether its images load, so it never ends an image-load outage.
 * An outage that goes quiet (no failure of its cause for OUTAGE_MS) is over too: the next failure of that cause starts a new
 * one with its own count and clock, and a WARN that was out is closed with INFO `artifact.render_recovered` recovered_by=quiet.
 * Not every cause is fallout (jeff:215, Debug = in detail, Info = it happened, Warn = about to break, Error = broke):
 * ERROR_CAUSES are things that broke and are said once at ERROR where detected, and NOTICE_CAUSES are the artifact page's own
 * doing (its script threw, it tried to navigate), said at INFO with the cause and never counted as an outage.
 */
export const OUTAGE_FAILURES = 3;
export const OUTAGE_MS = 30_000;

/** What a failure was doing: asking the host for a preview, asking it for a list, or drawing what it already had. */
export type OutageStage = 'preview' | 'list' | 'draw';

interface Outage { cause: string; stage: OutageStage; count: number; first: number; lastAt: number; warned: boolean; artifacts: Set<string>; last: Record<string, string | number | boolean | null>; surface: UISurface }
const outages = new Map<string, Outage>();
type Fields = Record<string, string | number | boolean | null>;

/** Broke, not fallout: a script the app needs did not load, or what the host sent cannot be read. The value is what makes it one line. */
const ERROR_CAUSES: Readonly<Record<string, 'cause' | 'artifact'>> = {
  mermaid_script_load_failed: 'cause', // once per page load: every diagram fails the same way until the app is reloaded
  receipt_invalid: 'artifact', // once per artifact (a list refresh or a redraw must not repeat it)
};
/** What the artifact's own page did (its script threw, it tried to leave): the app worked, so INFO, not an outage. */
const NOTICE_CAUSES: ReadonlySet<string> = new Set(['page_script_exception', 'navigation_blocked']);
/**
 * Host answers that say a preview isn't ready yet, or whose cause the host itself reports once: the PDF viewer still starting
 * (ERR-PREVIEW-PDF-STARTING), a preview still being made when its reply budget ran out (ERR-PREVIEW-WORKING), and a renderer
 * startup stuck past its guard (ERR-PREVIEW-PDF-STARTUP, logged by the host's one startup owner). The pane offers Try again;
 * here each is a DEBUG line only, never counted toward an outage, so an ordinary slow start doesn't raise a WARN of its own.
 */
export const PENDING_CAUSES: ReadonlySet<string> = new Set(['ERR-PREVIEW-PDF-STARTING', 'ERR-PREVIEW-WORKING', 'ERR-PREVIEW-PDF-STARTUP']);
/**
 * Host answers for something that broke and that the host's own owner already said once at ERROR: a PDF renderer startup
 * that failed (ERR-PREVIEW-PDF-STARTUP-FAILED; startup is once per process). Every card showing it is the same one failure,
 * so here it is a DEBUG line only, never an outage, and one broken startup pages once. A PDF engine failure after a good
 * startup (ERR-PREVIEW-PDF-ENGINE and the like) is not this: it still counts.
 */
export const HOST_REPORTED_CAUSES: ReadonlySet<string> = new Set(['ERR-PREVIEW-PDF-STARTUP-FAILED']);
const errored = new Set<string>();
const unreadableResults = new Set<string>();

function reportBroken(seen: Set<string>, key: string, cause: string, surface: UISurface, fields: Fields): void {
  if (seen.has(key)) return;
  if (seen.size > 200) seen.clear();
  seen.add(key);
  reportActiveUIEvent({ level: 'error', event: 'artifact.render_failed', surface, cause, fields });
}

// An unreadable result has no trusted receipt identity. Use its full text for in-memory dedupe only.
export function reportCardParseFailure(text: string): void {
  reportBroken(unreadableResults, text, 'card_parse_failed', 'chat', { family: 'unknown', size: text.length, digest: 'unavailable' });
}

/** Outages whose cause has been quiet for OUTAGE_MS are over; a WARN that was out is closed, and says it ended by going quiet. */
function expireQuiet(now: number): void {
  for (const [key, outage] of outages) {
    if (now - outage.lastAt <= OUTAGE_MS) continue;
    if (outage.warned) reportActiveUIEvent({ level: 'info', event: 'artifact.render_recovered', surface: outage.surface, cause: outage.cause,
      fields: { outage_failures: outage.count, outage_artifacts: outage.artifacts.size, outage_ms: outage.lastAt - outage.first, recovered_by: 'quiet' } });
    outages.delete(key);
  }
}

function warn(cause: string, outage: Outage, reason: 'failures' | 'duration'): void {
  if (outage.warned) return;
  outage.warned = true;
  reportActiveUIEvent({ level: 'warn', event: 'artifact.render_failed', surface: outage.surface, cause,
    fields: { ...outage.last, outage_failures: outage.count, outage_artifacts: outage.artifacts.size, outage_ms: Date.now() - outage.first, warned_after: reason } });
}

/** One preview failure. Returns nothing; the caller keeps its own on-screen message and Download. */
export function reportRenderFailure(cause: string, surface: UISurface, fields: Fields, stage: OutageStage = 'draw'): void {
  const broken = ERROR_CAUSES[cause];
  if (broken) {
    const key = broken === 'cause' ? cause : `${cause}:${String(fields.digest ?? '')}:${String(fields.id ?? '')}:${String(fields.version ?? '')}:${String(fields.size ?? '')}`;
    reportBroken(errored, key, cause, surface, fields);
    return;
  }
  if (NOTICE_CAUSES.has(cause)) { reportActiveUIEvent({ level: 'info', event: 'artifact.render_failed', surface, cause, fields }); return; }
  if (PENDING_CAUSES.has(cause)) { reportActiveUIEvent({ level: 'debug', event: 'artifact.preview_pending', surface, cause, fields }); return; }
  if (HOST_REPORTED_CAUSES.has(cause)) { reportActiveUIEvent({ level: 'debug', event: 'artifact.render_failed', surface, cause, fields: { ...fields, host_reported: true } }); return; }
  const now = Date.now();
  expireQuiet(now);
  const key = `${stage}:${cause}`;
  let outage = outages.get(key);
  if (!outage) {
    outage = { cause, stage, count: 0, first: now, lastAt: now, warned: false, artifacts: new Set(), last: fields, surface };
    outages.set(key, outage);
  }
  const held = outage;
  held.count += 1; held.last = fields; held.surface = surface; held.lastAt = now;
  held.artifacts.add(`${String(fields.digest ?? fields.id ?? '')}:${String(fields.version ?? '')}`);
  reportActiveUIEvent({ level: 'debug', event: 'artifact.render_failed', surface, cause, fields: { ...fields, outage_failures: held.count, outage_warned: held.warned } });
  if (held.warned) return;
  // The same rule as the host's engine tracker (artifactsvc/outage.go): 3 in a row, or 2+ over 30 s. A lone failure is the file's.
  if (held.count >= OUTAGE_FAILURES) warn(cause, held, 'failures');
  else if (held.count >= 2 && now - held.first >= OUTAGE_MS) warn(cause, held, 'duration');
}
/**
 * Something worked: the outages of that stage (and, when named, that cause) are over. Anything else stays open, so a failed
 * image keeps its cause while previews keep arriving.
 */
export function reportRenderOk(proof: { stage: OutageStage; cause?: string }): void {
  if (outages.size === 0) return;
  for (const [key, outage] of outages) {
    if (outage.stage !== proof.stage || (proof.cause !== undefined && outage.cause !== proof.cause)) continue;
    if (outage.warned) reportActiveUIEvent({ level: 'info', event: 'artifact.render_recovered', surface: outage.surface, cause: outage.cause,
      fields: { outage_failures: outage.count, outage_artifacts: outage.artifacts.size, outage_ms: Date.now() - outage.first, recovered_by: proof.stage } });
    outages.delete(key);
  }
}

/** Test seam: forget every outage and pending timer. */
export function resetRenderFailureGate(): void {
  outages.clear(); errored.clear(); unreadableResults.clear();
}
