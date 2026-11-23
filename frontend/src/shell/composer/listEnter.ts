import type { Editor } from '@tiptap/core';
import { reportActiveUIEvent } from '../../diagnostic/uiEvent';
import { causeText, composerWarn } from './composerMarkdown';

/**
 * Plain Enter inside a list: next bullet or number, or, on an empty item, out of the list (one level up when nested).
 * It is the list item's own Enter, run here so the decision is logged and a failure is named instead of lost.
 * False means nothing was done and the editor's own handling goes on.
 */
export function continueList(editor: Editor): boolean {
  const empty = editor.state.selection.$from.parent.content.size === 0;
  try {
    const applied = editor.commands.splitListItem('listItem');
    reportActiveUIEvent({ level: 'debug', event: 'composer.list.enter', surface: 'shell', fields: { decision: applied ? (empty ? 'empty_item_left_list' : 'next_item') : 'not_applied' } });
    if (!applied) composerWarn('composer.list.continue_failed', 'splitListItem did not apply inside a list item', { empty });
    return applied;
  } catch (error) {
    composerWarn('composer.list.continue_failed', causeText(error), { empty });
    return false;
  }
}
