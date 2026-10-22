import './ImageOutputChip.css';

/**
 * Gormlin's own "image generation is off" signal for the selected model
 * (imageOutputNotice.ts): a quiet chip beside the model and effort chips, so
 * the reason is on screen before anyone asks for an image. It opens Admin,
 * where the account's "Let models generate images" opt-in lives.
 */
export function ImageOutputChip({ notice, onOpenAdmin }: { readonly notice: string; readonly onOpenAdmin?: () => void }) {
  if (!onOpenAdmin) {
    return <span className="gormlinComposer__chip gormlinComposer__imageOutputChip" role="note" title={notice} aria-label={notice}>Images off</span>;
  }
  return (
    <button type="button" className="gormlinComposer__chip gormlinComposer__imageOutputChip gormlin-focus-ring target-size"
      title={notice} aria-label={`${notice} Opens Admin.`} onClick={onOpenAdmin}>
      Images off
    </button>
  );
}
