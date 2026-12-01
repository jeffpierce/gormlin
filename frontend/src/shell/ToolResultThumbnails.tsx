import type { ToolResultBlock } from './transcriptModel';
import { VerifiedImageView } from './VerifiedImageView';
import { GeneratedImageView } from './GeneratedImageView';
import { rowStateChild } from './TranscriptRowState';
import { generatedImageAlt } from './generatedImage';
import './ToolResultThumbnails.css';

export function ToolResultThumbnails({ blocks, toolName, rowStateKey, conversationId }: {
  readonly blocks: readonly ToolResultBlock[]; readonly toolName: string; readonly rowStateKey: string; readonly conversationId?: string;
}) {
  const images = blocks.flatMap((block, index) => block.kind === 'image' ? [{ block, index }] : []);
  if (images.length === 0) return null;
  const shown = images.slice(0, 3);
  return <div className="toolResultThumbnails" role="group" aria-label={`${toolName} images`}>
    {shown.map(({ block, index }, imageIndex) => {
      const imageKey = rowStateChild(rowStateKey, `block:${index}`);
      const description = block.filename || (block.generated ? generatedImageAlt(block.generated) : 'screenshot');
      const alt = `${toolName} image ${imageIndex + 1} of ${images.length}: ${description}`;
      return <div className="toolResultThumbnails__item" key={`${block.uri}:${index}`}>
        {block.generated
          ? <GeneratedImageView block={block} info={block.generated} rowStateKey={imageKey} presentationRowKey={rowStateKey} presentation={{ conversationId, source: 'generated' }} alt={alt} thumbnail />
          : <VerifiedImageView image={{ uri: block.uri, mediaType: block.mediaType, size: block.size }} alt={alt}
            rowStateKey={imageKey} presentationRowKey={rowStateKey} presentation={{ conversationId, source: 'tool' }} thumbnail />}
      </div>;
    })}
    {images.length > shown.length && <span className="toolResultThumbnails__more">+{images.length - shown.length}</span>}
  </div>;
}
