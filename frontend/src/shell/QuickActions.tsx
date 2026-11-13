import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactElement } from 'react';
import { Modal } from '../primitives/modal/Modal';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';
import './QuickActions.css';

export interface QuickAction {
  readonly id: string;
  readonly label: string;
  /** Shown right-aligned, e.g. the existing shortcut for the same action. */
  readonly hint?: string;
  readonly run: () => void;
}

export interface QuickActionsProps {
  readonly open: boolean;
  readonly onClose: () => void;
  readonly actions: readonly QuickAction[];
}

/** Command palette (Ctrl+Shift+P; Ctrl+K stays on conversation search). Type to
 * narrow the list, arrows move, Enter runs the highlighted action and closes. */
export function QuickActions({ open, onClose, actions }: QuickActionsProps): ReactElement {
  const [query, setQuery] = useState('');
  const [index, setIndex] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const listId = useId();
  useEffect(() => { if (open) { setQuery(''); setIndex(0); } }, [open]);
  const shown = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return needle === '' ? actions : actions.filter((action) => action.label.toLowerCase().includes(needle));
  }, [actions, query]);
  const current = Math.min(index, Math.max(0, shown.length - 1));
  const run = (action: QuickAction | undefined): void => {
    if (action === undefined) return;
    onClose();
    action.run();
  };
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>): void => {
    if (inputMethodOwnsKey(event, 'quick_actions', 'shell')) return; // accepting a candidate runs no action
    if (event.key === 'ArrowDown') { event.preventDefault(); setIndex(shown.length === 0 ? 0 : (current + 1) % shown.length); }
    else if (event.key === 'ArrowUp') { event.preventDefault(); setIndex(shown.length === 0 ? 0 : (current - 1 + shown.length) % shown.length); }
    else if (event.key === 'Enter') { event.preventDefault(); run(shown[current]); }
  };
  return <Modal open={open} onClose={onClose} title="Quick Actions" initialFocusRef={input} className="quickActions">
    <input ref={input} type="text" className="quickActions__input" role="combobox" aria-expanded="true" aria-controls={listId} aria-autocomplete="list"
      aria-activedescendant={shown[current] ? `${listId}-${shown[current].id}` : undefined} aria-label="Filter actions" placeholder="Type an action" value={query}
      onChange={(event) => { setQuery(event.target.value); setIndex(0); }} onKeyDown={onKeyDown} />
    <ul id={listId} role="listbox" aria-label="Actions" className="quickActions__list">
      {shown.map((action, position) => <li key={action.id} id={`${listId}-${action.id}`} role="option" aria-selected={position === current}
        className={`quickActions__item${position === current ? ' is-current' : ''}`} onMouseMove={() => setIndex(position)} onClick={() => run(action)}>
        <span>{action.label}</span>{action.hint ? <kbd>{action.hint}</kbd> : null}
      </li>)}
    </ul>
    {shown.length === 0 ? <p className="quickActions__empty" role="status">No action matches “{query.trim()}”.</p> : null}
  </Modal>;
}
