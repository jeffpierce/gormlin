import type { ToolResultBlock } from './transcriptModel';
import { VerifiedImageView } from './VerifiedImageView';
import { objectDownloadURI } from './ToolResultContent';
import { StatusIndicator } from '../primitives/status-indicator';
import { stateFor } from '../state-vocab';
import { generatedImageAlt, generatedImageCaption, type GeneratedImageInfo } from './generatedImage';
import './GeneratedImageView.css';

/** An image the model produced, inline in its reply: verified against the
 * stored object's digest, opened full size on click, and downloadable. A
 * generation that produced no stored image is a named failure row. */
export function GeneratedImageView({ block, info, rowStateKey }: {
  readonly block: Extract<ToolResultBlock, { kind: 'image' }>; readonly info: GeneratedImageInfo; readonly rowStateKey?: string;
}) {
  if (info.failure || block.uri === '') {
    const failure = info.failure ?? { code: 'not_reported', message: 'The image was not generated.' };
    return <div className="generatedImage__failure" role="note">
      <StatusIndicator state={stateFor('failed')} />
      <span title={failure.code}>Image generation failed: {failure.message}</span>
    </div>;
  }
  const alt = generatedImageAlt(info);
  const download = objectDownloadURI(block.uri, block.filename);
  return <figure className="generatedImage">
    <VerifiedImageView image={{ uri: block.uri, mediaType: block.mediaType, size: block.size }} alt={alt} className="generatedImage__image" rowStateKey={rowStateKey} />
    <figcaption className="generatedImage__caption">
      <span>{generatedImageCaption(info)}</span>
      {download && <a className="generatedImage__download" href={download} download={block.filename || true}>Download</a>}
    </figcaption>
  </figure>;
}
