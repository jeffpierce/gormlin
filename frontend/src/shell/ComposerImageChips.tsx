import type { ComposerImage } from './composerTypes';
import { VerifiedImageView } from './VerifiedImageView';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import './ComposerImageChips.css';

function stateWord(image: ComposerImage): string {
  if (image.state === 'receiving') return `Uploading ${Math.round((image.offset / Math.max(image.size, 1)) * 100)}%`;
  if (image.state === 'processing') return 'Processing';
  if (image.state === 'ready') return 'Ready';
  if (image.state === 'aborted') return 'Aborted';
  return 'Failed';
}
export function ComposerImageChips({ images, onRemove }: { readonly images: readonly ComposerImage[]; readonly onRemove: (image: ComposerImage) => void }) {
  if (images.length === 0) return null;
  return <div className="gormlinComposer__images" aria-label="Attached files">
    {images.map((image) => {
      const label = `${image.filename}, ${image.width !== undefined && image.height !== undefined ? `${image.width} by ${image.height} pixels, ` : ''}${stateWord(image)}`;
      return <div className="gormlinComposer__imageChip" key={image.id} role="group" aria-label={label}>
        {image.canonical?.type === 'image' ? <VerifiedImageView image={{ uri: image.canonical.uri, mediaType: image.canonical.media_type, size: image.canonical.size }} alt={image.filename} className="gormlinComposer__imagePreview" /> : null}
        <span className="gormlinComposer__imageState">
          <StatusIndicator showWord={false} state={stateFor(image.state === 'ready' ? 'saved' : image.state === 'failed' ? 'failed' : image.state === 'aborted' ? 'cancelled' : 'loading')} />
          {stateWord(image)}
        </span>
        <span className="gormlinComposer__imageName">{image.filename}</span>
        {image.canonical?.type === 'document' ? <span className="gormlinComposer__imageDims">{image.canonical.media_type}</span> : null}
        {image.width !== undefined && image.height !== undefined ? <span className="gormlinComposer__imageDims">{image.width} × {image.height}px</span> : null}
        <button type="button" className="target-size" aria-label={`Remove ${image.filename}`} onClick={() => onRemove(image)}>Remove</button>
      </div>;
    })}
  </div>;
}
