import { renderToStaticMarkup } from 'react-dom/server.browser';
import type { InboxItem } from '../../src/bridge/conversationInboxRequests';
import { PendingInbox, type InboxComposerControl } from '../../src/shell/PendingInbox';
export { reviewFeedbackText, reviewFeedbackContent } from '../../src/shell/reviewFeedbackInput';
export { inboxInputRows } from '../../src/shell/transcriptInboxInput';
export { contentRows, responseRows, entryRows } from '../../src/shell/transcriptCanonical';
export { inboxSegment, workingResponseContent, appendInboxFrame } from '../../src/shell/transcriptInbox';

export function renderPending(item: InboxItem) {
  const control: InboxComposerControl = { chips: [{ item, held: false }], busy: false, interrupt: async () => {}, escape: () => false,
    edit: async () => {}, remove: async () => {}, retry: async () => {}, restore: async () => {}, pauseEdit: () => {}, cancelEdit: () => {} };
  return renderToStaticMarkup(<PendingInbox control={control} />);
}
