import { renderToStaticMarkup } from 'react-dom/server.browser';
import { mergeNoticeHistory, noticeFromRow } from '../../src/shell/conversationNotices';
import { typedErrorRow } from '../../src/shell/transcriptModel';
import { toolCallStatus } from '../../src/shell/layoutTranscriptPresentation';
import { TranscriptErrorRow } from '../../src/shell/TranscriptErrorRow';

export { mergeNoticeHistory, noticeFromRow, typedErrorRow, toolCallStatus };
export const renderFailure = (error: Parameters<typeof TranscriptErrorRow>[0]['error']) => renderToStaticMarkup(<TranscriptErrorRow error={error} />);
