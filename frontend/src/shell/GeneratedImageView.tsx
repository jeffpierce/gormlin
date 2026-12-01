import { useEffect } from 'react';
import type { ToolResultBlock } from './transcriptModel';
import { VerifiedImageView } from './VerifiedImageView';
import { objectDownloadURI } from './ToolResultContent';
import { StatusIndicator } from '../primitives/status-indicator';
import { stateFor } from '../state-vocab';
import { generatedImageAlt, generatedImageCaption, type GeneratedImageInfo } from './generatedImage';
import './GeneratedImageView.css';
import { reportImageUnavailable, type ImagePresentationContext } from './imagePresentationReceipt';

/** An image the model produced, inline in its reply: verified against the
 * stored object's digest, opened full size on click, and downloadable. A
 * generation that produced no stored image is a named failure row. */
export function GeneratedImageView({ block, info, rowStateKey, presentation, presentationRowKey, thumbnail = false, alt: altOverride }: {
  readonly block: Extract<ToolResultBlock, { kind: 'image' }>; readonly info: GeneratedImageInfo; readonly rowStateKey?: string;
  /** Overrides the prompt-derived label, e.g. a thumbnail's 'image 2 of 3'. */
  readonly alt?: string;
  readonly presentation?: ImagePresentationContext;
  readonly presentationRowKey?: string;
  readonly thumbnail?: boolean;
}) {
  useEffect(() => {
    if (presentation && (info.failure || block.uri === '')) reportImageUnavailable(presentation, block.uri, block.size,
      info.failure?.message ?? 'The image result did not include a stored object.', presentationRowKey ?? rowStateKey);
  }, [block.size, block.uri, info.failure, presentation, presentationRowKey, rowStateKey]);
  if (info.failure || block.uri === '') {
    const failure = info.failure ?? { code: 'not_reported', message: 'The image was not generated.' };
    return <div className="generatedImage__failure" role={presentation ? 'alert' : 'note'} data-failure-code={failure.code}>
      <StatusIndicator state={stateFor('failed')} />
      <span title={failure.code}>{presentation ? 'Image was not shown to the operator: ' : 'Image generation failed: '}{failure.message}</span>
    </div>;
  }
  const alt = altOverride ?? generatedImageAlt(info);
  const download = objectDownloadURI(block.uri, block.filename);
  return <figure className="generatedImage">
    <VerifiedImageView image={{ uri: block.uri, mediaType: block.mediaType, size: block.size }} alt={alt} className="generatedImage__image" rowStateKey={rowStateKey} presentation={presentation} presentationRowKey={presentationRowKey} thumbnail={thumbnail} />
    <figcaption className="generatedImage__caption">
      <span>{generatedImageCaption(info)}</span>
      {download && <a className="generatedImage__download" href={download} download={block.filename || true}>Download</a>}
    </figcaption>
  </figure>;
}
