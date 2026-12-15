import { useRef } from 'react';
import { recordDiagnosticMetadata } from '../../diagnostic/metadataRing';
import { useDisplayDefaults } from '../displayDefaults';
import { DEFAULT_COMPOSER_HISTORY_ENTRIES, loadComposerHistory, recordComposerHistory, stepHistory, type HistoryBrowse } from './composerHistory';

export function useComposerHistory(draft: string, setDraft: (value: string) => void) {
  const limit = useDisplayDefaults().composerHistoryEntries ?? DEFAULT_COMPOSER_HISTORY_ENTRIES;
  const browse = useRef<HistoryBrowse | null>(null);
  const recalling = browse.current !== null && draft === browse.current.entries[browse.current.index];

  function clear(): void { browse.current = null; }

  function record(text: string): void {
    clear();
    try {
      const dropped = recordComposerHistory(text, limit);
      if (dropped > 0) recordDiagnosticMetadata('composer.history.storage_trimmed', { dropped, limit }, 'warn');
    } catch {
      recordDiagnosticMetadata('composer.history.storage_failed', { operation: 'record' }, 'warn');
    }
  }

  function onKeyDown(event: KeyboardEvent, atEdge: (direction: 'up' | 'down') => boolean): boolean {
    const direction = event.key === 'ArrowUp' ? 'up' : event.key === 'ArrowDown' ? 'down' : null;
    if (direction === null || event.shiftKey || event.altKey || event.ctrlKey || event.metaKey || !atEdge(direction)) return false;
    const step = stepHistory(recalling ? browse.current : null, draft, direction === 'up' ? -1 : 1, () => {
      try {
        return loadComposerHistory();
      } catch {
        recordDiagnosticMetadata('composer.history.storage_failed', { operation: 'read' }, 'warn');
        return [];
      }
    });
    if (step === null) { clear(); return false; }
    browse.current = step.browse;
    event.preventDefault();
    recordDiagnosticMetadata('composer.history.recalled', { direction, cleared: step.browse === null });
    if (step.show !== draft) setDraft(step.show);
    return true;
  }

  return { recalling, clear, record, onKeyDown };
}
