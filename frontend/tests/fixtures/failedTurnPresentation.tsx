import { cloneElement } from 'react';
import { ToolCallRow } from '../../src/shell/ToolCallRow';
import { renderToStaticMarkup } from 'react-dom/server.browser';
import { Transcript } from '../../src/shell/Transcript';
import { useLayoutToolCalls } from '../../src/shell/useLayoutToolCalls';
import type { ShellMessage } from '../../src/shell/transcriptModel';
export { projectConversationFrames } from '../../src/shell/conversationFrameProjection';
export { entryRows, contentRows } from '../../src/shell/transcriptCanonical';
export { inboxInputRows } from '../../src/shell/transcriptInboxInput';
export { compactStoppedMessages } from '../../src/shell/transcriptPresentation';
export { toolCallStatus } from '../../src/shell/layoutTranscriptPresentation';
function FailedTurn({ rows, expanded = false }: { rows: readonly ShellMessage[]; expanded?: boolean }) {
  const renderToolCall = useLayoutToolCalls();
  return <Transcript messages={rows} renderToolCall={(segment) => {
    const row = renderToolCall(segment);
    return expanded && row?.type === ToolCallRow ? cloneElement(row, { defaultExpanded: true }) : row;
  }} assistantLabel="prime" />;
}
export const renderFailureRows = (rows: readonly ShellMessage[]) => renderToStaticMarkup(<FailedTurn rows={rows} />);
export const renderExpandedFailureRows = (rows: readonly ShellMessage[]) => renderToStaticMarkup(<FailedTurn rows={rows} expanded />);
