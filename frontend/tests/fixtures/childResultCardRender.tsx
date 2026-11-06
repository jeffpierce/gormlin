import { renderToStaticMarkup } from 'react-dom/server.browser';
import { Transcript } from '../../src/shell/Transcript';
import type { ShellMessage } from '../../src/shell/transcriptModel';
export { entryRows, responseRows } from '../../src/shell/transcriptCanonical';
export { workingResponseContent, appendInboxFrame } from '../../src/shell/transcriptInbox';
export { rememberChildResultLabel } from '../../src/shell/childResultLabels';
export { renderPending } from './reviewFeedbackPresentation';

export const renderRows = (rows: readonly ShellMessage[]) => renderToStaticMarkup(<Transcript messages={rows} renderToolCall={() => null}
  parentConversationId="parent-conversation" onOpenChildResult={() => undefined} />);
