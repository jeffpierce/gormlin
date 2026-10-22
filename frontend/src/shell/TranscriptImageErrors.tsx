import type { ComposerImage } from './composerTypes';
import { TranscriptLocalNotice } from './TranscriptLocalNotice';

export function TranscriptImageErrors({ images, onRetry }: {
  readonly images: readonly ComposerImage[];
  readonly onRetry: (image: ComposerImage) => void;
}) {
  return <>{images.filter((image) => image.state === 'failed' || image.state === 'aborted').map((image) =>
    <TranscriptLocalNotice key={image.id} message={`${image.filename}: ${image.error || (image.state === 'aborted' ? 'Attachment stopped.' : 'Attachment failed.')}`}
      action="Retry attachment" onAction={() => onRetry(image)} />)}</>;
}
