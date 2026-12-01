import type { ToolResultBlock } from './transcriptModel';
import { GeneratedImageView } from './GeneratedImageView';
import { VerifiedImageView } from './VerifiedImageView';
import type { ImagePresentationSource } from './imagePresentationReceipt';
import { rowStateChild } from './TranscriptRowState';

type ImageBlock = Extract<ToolResultBlock, { kind: 'image' }>;

export function TranscriptInboxImages({ images, rowStateKey, conversationId, source }: {
  readonly images: readonly ImageBlock[]; readonly rowStateKey: string; readonly conversationId?: string;
  readonly source?: ImagePresentationSource;
}) {
  return <>{images.map((image, index) => {
    const presentation = source ? { conversationId, source } : undefined;
    const key = rowStateChild(rowStateKey, `image:${index}:${image.uri}`);
    return image.generated
      ? <GeneratedImageView key={image.uri} block={image} info={image.generated} rowStateKey={key} presentation={presentation} />
      : <VerifiedImageView key={image.uri} image={image} alt={image.filename || 'Attached image'} rowStateKey={key} presentation={presentation} />;
  })}</>;
}
