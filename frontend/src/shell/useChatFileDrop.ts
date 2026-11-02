import { useCallback, useRef, useState, type DragEvent } from 'react';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { dragHasFiles } from './fileDropGuard';

/**
 * Drop zone for the whole chat surface. A drag counter (enter/leave fire for
 * every child element crossed) keeps the overlay from flickering: it shows on
 * the first enter and hides only when the counter returns to zero.
 */
export function useChatFileDrop(attach: (files: File[]) => void) {
  const depth = useRef(0);
  const [active, setActive] = useState(false);
  const onDragEnter = useCallback((event: DragEvent) => {
    if (!dragHasFiles(event.dataTransfer)) return;
    event.preventDefault();
    depth.current += 1;
    setActive(true);
  }, []);
  const onDragOver = useCallback((event: DragEvent) => {
    if (!dragHasFiles(event.dataTransfer)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'copy';
  }, []);
  const onDragLeave = useCallback((event: DragEvent) => {
    if (!dragHasFiles(event.dataTransfer)) return;
    depth.current = Math.max(0, depth.current - 1);
    if (depth.current === 0) setActive(false);
  }, []);
  const onDrop = useCallback((event: DragEvent) => {
    if (!dragHasFiles(event.dataTransfer)) return;
    event.preventDefault();
    depth.current = 0;
    setActive(false);
    const files = Array.from(event.dataTransfer.files);
    recordDiagnosticMetadata('chat.file_drop', { files: files.length });
    if (files.length > 0) attach(files);
  }, [attach]);
  return { active, handlers: { onDragEnter, onDragOver, onDragLeave, onDrop } };
}
