/**
 * Dropping a file on the shell makes the browser navigate the shell document to
 * that file, replacing the application (the host logs shell.cef.navigation.failed
 * and the window is left broken). The shell has no general file-drop target, so a
 * file drag is never allowed to take its default action. The composer's own drop
 * handler runs first and attaches dropped images.
 */
export function blockFileDropNavigation(target: Window): void {
  const carriesFiles = (event: DragEvent): boolean => event.dataTransfer?.types.includes('Files') === true;
  target.addEventListener('dragover', (event) => { if (carriesFiles(event)) event.preventDefault(); });
  target.addEventListener('drop', (event) => { if (carriesFiles(event)) event.preventDefault(); });
}
