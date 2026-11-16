/**
 * A row menu offers what can be done to one row right now. An item that does
 * not apply in the row's state is left out, never shown greyed, and every item
 * calls a handler the row already uses for the same action elsewhere.
 */
export type RowMenuGroup = 'open' | 'act' | 'copy' | 'danger';

/** One offered action, before it is bound to its handler. */
export interface RowMenuChoice<K extends string = string> {
  /** Stable machine name, reported with the receipt; never shown. */
  readonly key: K;
  readonly label: string;
  /** Items of one group sit together; a separator falls between groups and destructive items come last. */
  readonly group: RowMenuGroup;
  /** The id the action acts on, reported with the choice. */
  readonly actedOn: string;
}

export interface RowMenuItem extends RowMenuChoice {
  readonly run: () => void;
}

/** What the menu is about: who it is for, for the accessible name and the receipts. */
export interface RowMenuSubject {
  readonly surface: 'board' | 'jobs' | 'admin';
  /** Row kind, e.g. run, task, hold. */
  readonly kind: string;
  /** The row's state as the host reported it. */
  readonly state: string;
  /** The row's own id. */
  readonly id: string;
  /** The menu's accessible name, e.g. "Run actions for Nightly build". */
  readonly label: string;
}

/** Keeps the given order and moves destructive items to the end. */
export function orderRowMenu<K extends string>(choices: readonly RowMenuChoice<K>[]): RowMenuChoice<K>[] {
  return [...choices.filter((item) => item.group !== 'danger'), ...choices.filter((item) => item.group === 'danger')];
}

/** Binds each offered key to the handler that performs it; the handler map names every key the row can offer. */
export function bindRowMenu<K extends string>(choices: readonly RowMenuChoice<K>[], handlers: Readonly<Record<K, () => void>>): RowMenuItem[] {
  return orderRowMenu(choices).map((choice) => ({ ...choice, run: handlers[choice.key] }));
}
