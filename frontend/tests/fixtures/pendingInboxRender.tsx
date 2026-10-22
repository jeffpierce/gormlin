import { renderToStaticMarkup } from 'react-dom/server.browser';
import { Transcript } from '../../src/shell/Transcript';
import { inboxInputRows } from '../../src/shell/transcriptInboxInput';
import type { InboxComposerControl } from '../../src/shell/PendingInbox';
import type { PendingInboxChip } from '../../src/shell/useConversationInbox';
import type { ShellMessage } from '../../src/shell/transcriptModel';

export function renderPendingBatch(chips: readonly PendingInboxChip[]) {
  const rows = inboxInputRows(chips.map((chip) => chip.item), {}, (value): ShellMessage[] => {
    const blocks = (value as { blocks: { type: string; text?: string }[] }).blocks;
    return [{ id: 'content', role: 'user', segments: blocks.filter((block) => block.type === 'text')
      .map((block, index) => ({ kind: 'text', id: `text-${index}`, text: block.text ?? '' })) }];
  }, { kind: 'human', principal_id: 'operator' });
  const noop = async () => undefined;
  const control: InboxComposerControl = { chips, busy: false, interrupt: noop, escape: () => false,
    edit: noop, remove: noop, retry: noop, restore: noop, pauseEdit: () => undefined, cancelEdit: () => undefined };
  return renderToStaticMarkup(<Transcript messages={rows} pendingInbox={control} viewerPrincipalId="operator" renderToolCall={() => null} />);
}
