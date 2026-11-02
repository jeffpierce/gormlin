import type { ToolResultFileBlock } from './Transcript';

function sizeText(size: number | null): string {
  if (size === null) return '';
  return size < 1024 ? `${size} B` : size < 1024 * 1024 ? `${(size / 1024).toFixed(1)} KiB` : `${(size / (1024 * 1024)).toFixed(1)} MiB`;
}

/** An operator-attached file in the transcript: name, media type and size. The bytes stay in the saved conversation. */
export function TranscriptFileChip({ block }: { readonly block: ToolResultFileBlock }) {
  const detail = [block.mediaType, sizeText(block.size)].filter((part) => part !== '').join(', ');
  return <div className="gormlinTranscript__file" role="group" aria-label={`Attached file ${block.filename}${detail ? `, ${detail}` : ''}`}>
    <strong>{block.filename || 'Attached file'}</strong>{detail ? <span> {detail}</span> : null}
  </div>;
}
