import './ChatDropOverlay.css';

/** Covers the chat surface while files are dragged over it. Pointer events pass through so the drag counter stays steady. */
export function ChatDropOverlay({ active }: { readonly active: boolean }) {
  if (!active) return null;
  return <div className="chatDropOverlay" role="status" aria-live="polite">
    <p>Drop files to attach them to this conversation</p>
  </div>;
}
