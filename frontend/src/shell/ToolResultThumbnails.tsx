import type { ToolResultBlock } from './transcriptModel';
import { VerifiedImageView } from './VerifiedImageView';
import { GeneratedImageView } from './GeneratedImageView';
import { rowStateChild } from './TranscriptRowState';
import { generatedImageAlt } from './generatedImage';
import './ToolResultThumbnails.css';

type ImageBlock = Extract<ToolResultBlock, { kind: 'image' }>;

export function ToolResultThumbnails({ blocks, toolName, rowStateKey, conversationId }: {
  readonly blocks: readonly ToolResultBlock[]; readonly toolName: string; readonly rowStateKey: string; readonly conversationId?: string;
}) {
  const images = blocks.filter((block): block is ImageBlock => block.kind === 'image');
  if (images.length === 0) return null;
  const shown = images.slice(0, 3);
  return <div className="toolResultThumbnails" aria-label={`${toolName} images`}>
    {shown.map((block, index) => {
      const imageKey = rowStateChild(rowStateKey, `thumbnail:${block.uri}:${index}`);
      const filename = block.filename || 'screenshot';
      const alt = `${toolName} ${block.generated ? generatedImageAlt(block.generated) : filename}`;
      return <div className="toolResultThumbnails__item" key={`${block.uri}:${index}`}>
        {block.generated
          ? <GeneratedImageView block={block} info={block.generated} rowStateKey={imageKey} presentationRowKey={rowStateKey} presentation={{ conversationId, source: 'tool' }} thumbnail />
          : <VerifiedImageView image={{ uri: block.uri, mediaType: block.mediaType, size: block.size }} alt={alt}
            rowStateKey={imageKey} presentationRowKey={rowStateKey} presentation={{ conversationId, source: 'tool' }} thumbnail />}
      </div>;
    })}
    {images.length > shown.length && <span className="toolResultThumbnails__more">+{images.length - shown.length}</span>}
  </div>;
}
