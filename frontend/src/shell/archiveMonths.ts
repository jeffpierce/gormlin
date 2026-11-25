import type { UISurface } from '../bridge/generated/uiEvent.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/**
 * Archived chats and jobs are kept by month (ruling gormlin:198): the host files each one under the month of its
 * last activity (YYYY-MM, a folder of that name on disk) and lists them newest month first, so one month's rows are
 * always together. These helpers group a list by that month and delete a whole month through each item's own delete,
 * so every check a single delete makes still applies to each item.
 */

/** "November 2026" for "2026-11"; the raw text for anything else. */
export function monthLabel(month: string): string {
  const match = /^(\d{4})-(\d{2})$/.exec(month);
  if (!match) return month || 'Unknown month';
  const date = new Date(Date.UTC(Number(match[1]), Number(match[2]) - 1, 1));
  return date.toLocaleString(undefined, { month: 'long', year: 'numeric', timeZone: 'UTC' });
}

export interface MonthGroup<Row> { readonly month: string; readonly rows: readonly Row[] }

/** Splits rows (already newest month first) into one group per month, keeping their order. */
export function groupByMonth<Row>(rows: readonly Row[], monthOf: (row: Row) => string): MonthGroup<Row>[] {
  const groups: { month: string; rows: Row[] }[] = [];
  for (const row of rows) {
    const month = monthOf(row);
    const last = groups[groups.length - 1];
    if (last && last.month === month) last.rows.push(row);
    else groups.push({ month, rows: [row] });
  }
  return groups;
}

export interface MonthDeletePlan<Row> {
  readonly month: string;
  /** Reads one page of the list from the top (cursor '') or from a cursor; next is '' on the last page. */
  readonly readPage: (cursor: string) => Promise<{ rows: readonly Row[]; next: string }>;
  readonly monthOf: (row: Row) => string;
  readonly idOf: (row: Row) => string;
  readonly nameOf: (row: Row) => string;
  /** The item's own delete; a refusal throws with its plain cause. */
  readonly remove: (id: string) => Promise<void>;
  readonly causeOf: (error: unknown) => string;
  /** What the rows are, plural, for the result line: 'archived chats', 'archived jobs'. */
  readonly noun: string;
  readonly surface: UISurface;
}

/** Every row of month, reading pages from the top until a row of an older month or the last page. */
async function rowsOfMonth<Row>(plan: MonthDeletePlan<Row>): Promise<Row[]> {
  let lastError: unknown;
  for (let attempt = 0; attempt < 3; attempt++) { // a page cut from an archive that changed meanwhile starts again
    try {
      const found: Row[] = [];
      let cursor = '';
      for (;;) {
        const page = await plan.readPage(cursor);
        found.push(...page.rows.filter((row) => plan.monthOf(row) === plan.month));
        const last = page.rows[page.rows.length - 1];
        if (!page.next || !last || plan.monthOf(last) < plan.month) return found;
        cursor = page.next;
      }
    } catch (error) { lastError = error; }
  }
  throw lastError;
}

/**
 * Deletes every item of the month, one at a time, through its own delete, and returns the result in plain words.
 * An item whose delete is refused (still running, still in use) is kept and named with its cause. The month and
 * the counts go to the log as one UI event.
 */
export async function deleteArchivedMonth<Row>(plan: MonthDeletePlan<Row>): Promise<string> {
  const label = monthLabel(plan.month);
  let rows: Row[];
  try { rows = await rowsOfMonth(plan); }
  catch (error) {
    reportActiveUIEvent({ level: 'warn', event: 'archive.month.delete_unread', surface: plan.surface, cause: plan.causeOf(error), fields: { month: plan.month } });
    return `Nothing was deleted: the ${plan.noun} of ${label} could not be read (${plan.causeOf(error)}).`;
  }
  const kept: string[] = [];
  let deleted = 0;
  for (const row of rows) {
    try { await plan.remove(plan.idOf(row)); deleted++; }
    catch (error) { kept.push(`${plan.nameOf(row)}: ${plan.causeOf(error)}`); }
  }
  reportActiveUIEvent({ level: 'info', event: 'archive.month.deleted', surface: plan.surface,
    fields: { month: plan.month, listed: rows.length, deleted, kept: kept.length } });
  if (rows.length === 0) return `Nothing is left in ${label}.`;
  const done = `Deleted ${deleted} of ${rows.length} ${plan.noun} from ${label}.`;
  if (kept.length === 0) return done;
  const shown = kept.slice(0, 5).join('; ');
  return `${done} ${kept.length} ${kept.length === 1 ? 'was' : 'were'} kept: ${shown}${kept.length > 5 ? `; and ${kept.length - 5} more` : ''}.`;
}
