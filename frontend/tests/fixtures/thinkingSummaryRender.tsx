import { renderToStaticMarkup } from 'react-dom/server';
import { ThinkingDisclosure } from '../../src/shell/ThinkingDisclosure';
import { entryRows } from '../../src/shell/transcriptCanonical';

export function renderThinkingSummary(text?: string): string {
  const messages = entryRows([{ Input: { blocks: [{ type: 'text', text: 'question' }] }, Outcome: 'completed',
    Response: { blocks: [{ type: 'reasoning', ...(text === undefined ? {} : { text }),
      provider_part: { format: 'openai.encrypted-reasoning.v1', signature: 'opaque-continuation-never-display' },
      data: [{ type: 'summary_text', text: '' }] }, { type: 'text', text: 'answer' }] } }]);
  return renderToStaticMarkup(<>{messages.flatMap((message) => message.segments).map((segment) =>
    segment.kind === 'thinking' ? <ThinkingDisclosure key={segment.id} text={segment.text} defaultOpen /> : null)}</>);
}
