import { useEffect, useRef, useState } from 'react';
import { Modal } from '../primitives/modal';
import { useFocusRing } from '../primitives/focus';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { useStoredVerifiedImage, useVerifiedImage, type VerifiedImageInput } from './useVerifiedImage';
import './VerifiedImageView.css';
import { useTranscriptRowValue } from './TranscriptRowState';

type Props = { readonly image: VerifiedImageInput; readonly alt: string; readonly className?: string; readonly rowStateKey?: string };

export function VerifiedImageView(props: Props) {
  return props.rowStateKey === undefined ? <LocalImageView {...props} /> : <TranscriptImageView {...props} rowStateKey={props.rowStateKey} />;
}

function LocalImageView({ image, alt, className = 'verifiedImageView__image' }: Props) {
  const [open, setOpen] = useState(false);
  const verified = useVerifiedImage(image);
  return <ImageView image={image} alt={alt} className={className} open={open} setOpen={setOpen} verified={verified} />;
}

function TranscriptImageView({ image, alt, className = 'verifiedImageView__image', rowStateKey }: Props & { readonly rowStateKey: string }) {
  const [open, setOpen] = useTranscriptRowValue(rowStateKey, 'image.open', false);
  const verified = useStoredVerifiedImage(image, rowStateKey);
  return <ImageView image={image} alt={alt} className={className} open={open} setOpen={setOpen} verified={verified} />;
}

function ImageView({ image, alt, className, open, setOpen, verified }: {
  readonly image: VerifiedImageInput; readonly alt: string; readonly className: string; readonly open: boolean;
  readonly setOpen: (next: boolean | ((current: boolean) => boolean)) => void;
  readonly verified: ReturnType<typeof useVerifiedImage>;
}) {
  const triggerRef = useRef<HTMLButtonElement>(null);
  const focusRing = useFocusRing({ className: 'verifiedImageView__trigger target-size' });
  useEffect(() => { if (verified.status === 'failed') setOpen(false); }, [verified.status]);
  if (verified.status === 'loading') return <div className="verifiedImageView__status"><StatusIndicator state={stateFor('loading')} /><span>Verifying image…</span></div>;
  if (verified.status === 'failed') return <div className="verifiedImageView__status"><StatusIndicator state={stateFor('failed')} /><span>{verified.error ?? 'Image preview unavailable.'}</span><button type="button" className="target-size" onClick={verified.retry}>Retry</button></div>;
  return <>
    <button {...focusRing} ref={triggerRef} type="button" aria-label={`View full size: ${alt}`} onClick={() => setOpen(true)}>
      <img key={verified.reloadKey} className={className} src={verified.src} alt={alt} onError={verified.reportDecodeFailure} />
    </button>
    <Modal open={open} onClose={() => setOpen(false)} title={alt} returnFocusRef={triggerRef}>
      <img className="verifiedImageView__full" src={verified.src} alt={alt} onError={verified.reportDecodeFailure} />
    </Modal>
  </>;
}
