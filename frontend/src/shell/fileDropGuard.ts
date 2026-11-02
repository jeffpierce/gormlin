import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';

/** True when a drag carries files (as opposed to text or a link being dragged). */
export function dragHasFiles(data: DataTransfer | null): boolean {
  return data !== null && Array.from(data.types).includes('Files');
}

/**
 * Window-level default prevention: a file dropped anywhere in the shell must
 * never make the browser navigate to it (file:///...). Chat's own drop zone
 * handles the drop before this runs; everywhere else the drop is refused.
 */
export function installFileDropGuard(target: Window = window): () => void {
  const over = (event: DragEvent): void => {
    if (!dragHasFiles(event.dataTransfer) || event.defaultPrevented) return; // a drop zone already took it
    event.preventDefault();
    if (event.dataTransfer !== null) event.dataTransfer.dropEffect = 'none';
  };
  const drop = (event: DragEvent): void => {
    if (!dragHasFiles(event.dataTransfer)) return;
    event.preventDefault();
    recordDiagnosticMetadata('shell.file_drop.default_prevented', { files: event.dataTransfer?.files.length ?? 0 });
  };
  target.addEventListener('dragover', over);
  target.addEventListener('drop', drop);
  return () => { target.removeEventListener('dragover', over); target.removeEventListener('drop', drop); };
}
