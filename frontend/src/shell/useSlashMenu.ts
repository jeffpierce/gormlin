import { useEffect, useId, useState, type KeyboardEvent } from 'react';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { SLASH_ALL_ROW, slashRows, type SlashRow } from './slashCommands';

interface SlashMenuInput {
  readonly draft: string;
  readonly disabled: boolean;
  readonly setDraft: (text: string) => void;
  /** Sends text exactly as typing it and pressing Enter would; false when sending is not possible now. */
  readonly run: (text: string) => boolean;
}

export interface SlashMenu {
  readonly open: boolean;
  readonly rows: readonly SlashRow[];
  readonly active: number;
  readonly listId: string;
  readonly optionId: (index: number) => string;
  readonly choose: (index: number, how: 'enter' | 'tab' | 'click') => void;
  /** True when the key was the menu's. */
  readonly onKeyDown: (event: KeyboardEvent<HTMLTextAreaElement>) => boolean;
}

export function useSlashMenu({ draft, disabled, setDraft, run }: SlashMenuInput): SlashMenu {
  const id = useId().replace(/:/g, '');
  const [showAll, setShowAll] = useState(false);
  const [active, setActive] = useState(0);
  const [dismissed, setDismissed] = useState<string | null>(null);
  const rows = disabled || dismissed === draft ? [] : slashRows(draft, showAll);
  const open = rows.length > 0;
  useEffect(() => { setActive(0); }, [draft, showAll]);
  // Every reopening starts in the short view.
  useEffect(() => { if (!open) setShowAll(false); }, [open]);
  const current = Math.min(active, Math.max(rows.length - 1, 0));

  function choose(index: number, how: 'enter' | 'tab' | 'click'): void {
    const row = rows[index];
    if (row === undefined) return;
    if (row === SLASH_ALL_ROW) {
      recordDiagnosticMetadata('composer.slash.choose', { row: index, how, action: 'all' }, 'debug');
      setShowAll(true);
      return;
    }
    const ran = how !== 'tab' && row.run_on_enter && run(row.text);
    recordDiagnosticMetadata('composer.slash.choose', { command: row.text, row: index, how, action: ran ? 'run' : 'insert' }, 'debug');
    if (!ran) setDraft(row.takes_message ? `${row.text} ` : row.text);
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>): boolean {
    if (!open) return false;
    const key = event.key;
    if (key === 'ArrowDown' || key === 'ArrowUp') {
      setActive((current + (key === 'ArrowDown' ? 1 : rows.length - 1)) % rows.length);
    } else if (key === 'Escape') {
      recordDiagnosticMetadata('composer.slash.escape', { rows: rows.length }, 'debug');
      setDismissed(draft);
    } else if (key === 'Tab' && !event.shiftKey) {
      choose(current, 'tab');
    } else if (key === 'Enter' && !event.shiftKey && !event.ctrlKey && !event.metaKey) {
      const row = rows[current];
      // A fully typed command is already what the user means; Enter sends it.
      if (row !== undefined && row !== SLASH_ALL_ROW && row.text === draft) return false;
      choose(current, 'enter');
    } else return false;
    event.preventDefault(); event.stopPropagation();
    return true;
  }

  return { open, rows, active: current, listId: `${id}-slash`, optionId: (index) => `${id}-slash-${index}`, choose, onKeyDown };
}
