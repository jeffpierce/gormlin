import type { ComposerImage } from './composerTypes';
import { TranscriptLocalNotice } from './TranscriptLocalNotice';

/** Refusals about the file itself: the same bytes are refused again, so Retry cannot succeed. */
const PERMANENT_REFUSALS = ['UNSUPPORTED-TYPE', 'INVALID-IMAGE', 'IMAGE-DIMENSIONS', 'IMAGE-TOO-LARGE'];
export const retryCanHelp = (errorCode: string | undefined): boolean =>
  errorCode === undefined || !PERMANENT_REFUSALS.some((kind) => errorCode.endsWith(kind));

export function TranscriptImageErrors({ images, onRetry }: {
  readonly images: readonly ComposerImage[];
  readonly onRetry: (image: ComposerImage) => void;
}) {
  return <>{images.filter((image) => image.state === 'failed' || image.state === 'aborted').map((image) =>
    <TranscriptLocalNotice key={image.id} message={`${image.filename}: ${image.error || (image.state === 'aborted' ? 'Attachment stopped.' : 'Attachment failed.')}`}
      {...(retryCanHelp(image.errorCode) ? { action: 'Retry attachment', onAction: () => onRetry(image) } : {})} />)}</>;
}
