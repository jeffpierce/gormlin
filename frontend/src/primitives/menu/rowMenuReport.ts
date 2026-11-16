import { reportActiveUIEvent } from '../../diagnostic/uiEvent';
import type { RowMenuItem, RowMenuSubject } from './rowMenuTypes';

export type RowMenuOpenedBy = 'pointer' | 'keyboard';

let sequence = 0;

/** One receipt when a row menu opens: which row, its state, the items offered by key, and how it was opened. Ids only. */
export function reportRowMenuOpened(subject: RowMenuSubject, items: readonly RowMenuItem[], openedBy: RowMenuOpenedBy): string {
  sequence = sequence >= 2_147_483_647 ? 1 : sequence + 1;
  const operation = `row-menu-${sequence}`;
  reportActiveUIEvent({ level: 'info', event: 'row_menu.opened', surface: subject.surface, operation_id: operation,
    fields: { row_kind: subject.kind, row_state: subject.state, row_id: subject.id, items: items.map((item) => item.key).join(','),
      item_count: items.length, opened_by: openedBy } });
  return operation;
}

/** One receipt when an item is chosen: the item's key and the id it acts on. */
export function reportRowMenuChosen(subject: RowMenuSubject, operation: string, item: RowMenuItem): void {
  reportActiveUIEvent({ level: 'info', event: 'row_menu.chosen', surface: subject.surface, operation_id: operation,
    fields: { row_kind: subject.kind, row_state: subject.state, row_id: subject.id, item: item.key, acted_on: item.actedOn } });
}
