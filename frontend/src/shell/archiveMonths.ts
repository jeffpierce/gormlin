import type { UISurface } from '../bridge/generated/uiEvent.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { typedErrorOf } from './transcriptModel';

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

/** Splits rows into one group per month, keeping the host's order within each month. */
export function groupByMonth<Row>(rows: readonly Row[], monthOf: (row: Row) => string): MonthGroup<Row>[] {
  const groups = new Map<string, Row[]>();
  for (const row of rows) {
    const month = monthOf(row);
    const group = groups.get(month);
    if (group) group.push(row);
    else groups.set(month, [row]);
  }
  return [...groups].sort(([a], [b]) => b.localeCompare(a)).map(([month, rows]) => ({ month, rows }));
}

export const isMonthlyArchiveJob = (job: { kind: string }) => job.kind === 'child' || job.kind === 'dag' || job.kind === 'goal';
export const archiveItemGone = (error: unknown) => typedErrorOf(error)?.code === 'ERR-ARCHIVE-ITEM-GONE';

export interface MonthDeletePlan<Row> {
  readonly month: string;
  /** Reads one page of the list from the top (cursor '') or from a cursor; next is '' on the last page. */
  readonly readPage: (cursor: string) => Promise<{ rows: readonly Row[]; next: string; reset?: boolean }>;
  readonly monthOf: (row: Row) => string;
  readonly includesRow?: (row: Row) => boolean;
  readonly idOf: (row: Row) => string;
  readonly nameOf: (row: Row) => string;
  /** The item's own delete; a refusal throws with its plain cause. */
  readonly remove: (id: string) => Promise<void>;
  readonly causeOf: (error: unknown) => string;
  /** What the rows are, plural, for the result line: 'archived chats', 'archived jobs'. */
  readonly noun: string;
  readonly surface: UISurface;
}

/** Takes an inventory before deleting so erasing one page cannot invalidate the next cursor. */
async function rowsOfMonth<Row>(plan: MonthDeletePlan<Row>): Promise<Row[]> {
  let lastError: unknown;
  for (let attempt = 0; attempt < 3; attempt++) { // a page cut from an archive that changed meanwhile starts again
    try {
      const found = new Map<string, Row>();
      const cursors = new Set<string>();
      let cursor = '';
      for (;;) {
        const page = await plan.readPage(cursor);
        if (page.reset && cursor) throw new Error('The archive restarted while reading its pages.');
        for (const row of page.rows) {
          if (plan.monthOf(row) === plan.month && (plan.includesRow?.(row) ?? true)) found.set(plan.idOf(row), row);
        }
        const last = page.rows[page.rows.length - 1];
        if (!page.next || (last && plan.monthOf(last) < plan.month)) return [...found.values()];
        if (!last || cursors.has(page.next)) throw new Error('The archive did not advance to the next page.');
        cursors.add(page.next);
        cursor = page.next;
      }
    } catch (error) { lastError = error; }
  }
  throw lastError;
}

/**
 * Deletes every item of the month, one at a time, through its own delete, and returns the result in plain words.
 * An item whose delete is refused is kept and named with its cause.
 */
export async function deleteArchivedMonth<Row>(plan: MonthDeletePlan<Row>): Promise<string> {
  const label = monthLabel(plan.month);
  const started = performance.now();
  const operation_id = crypto.randomUUID();
  const fields = { month: plan.month };
  const receipt = (listed: number, deleted: number, kept: number, failed: number, gone: number, cause?: string) => {
    reportActiveUIEvent({ level: 'info', event: 'archive.month.deleted', surface: plan.surface, operation_id, cause,
      fields: { ...fields, listed, deleted, kept, failed, gone, elapsed_ms: Math.round(performance.now() - started) } });
  };
  let rows: Row[];
  try { rows = await rowsOfMonth(plan); }
  catch (error) {
    const cause = plan.causeOf(error);
    receipt(0, 0, 0, 1, 0, cause);
    return `Could not read the ${plan.noun} for ${label}. ${cause}`;
  }
  const kept: string[] = [];
  const failed: string[] = [];
  let deleted = 0;
  let gone = 0;
  for (const row of rows) {
    const id = plan.idOf(row);
    try { await plan.remove(id); deleted++; }
    catch (error) {
      if (archiveItemGone(error)) { gone++; continue; }
      const cause = plan.causeOf(error);
      const list = typedErrorOf(error)?.code === 'ERR-ARCHIVE-DELETE-KEPT' ? kept : failed;
      list.push(`${plan.nameOf(row)}: ${cause}`);
      reportActiveUIEvent({ level: 'info', event: list === kept ? 'archive.month.item_kept' : 'archive.month.item_failed',
        surface: plan.surface, operation_id, cause, fields: { ...fields, item_id: id } });
    }
  }
  receipt(rows.length, deleted, kept.length, failed.length, gone);
  if (rows.length === 0) return `Nothing is left in ${label}.`;
  const result = [`Deleted ${deleted} of ${rows.length} ${plan.noun} from ${label}.`];
  if (gone) result.push(`${gone} ${gone === 1 ? 'was' : 'were'} already gone.`);
  if (kept.length) result.push(reasonSummary(`${kept.length} kept`, kept));
  if (failed.length) result.push(reasonSummary(`${failed.length} could not be deleted`, failed));
  return result.join(' ');
}

function reasonSummary(label: string, items: readonly string[]): string {
  return `${label} (${items.slice(0, 5).join('; ')}${items.length > 5 ? `; and ${items.length - 5} more` : ''}).`;
}
