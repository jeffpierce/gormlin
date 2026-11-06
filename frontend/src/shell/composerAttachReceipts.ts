import { pageHostClient } from '../bridge/client';

/**
 * Debug receipts (module ui.events) along the attach path: picker clicked, selection delivered to the page, paste seen,
 * batch accepted or refused. Counts, media types and sizes only; never file names or contents. The host drops them
 * unless ui.events (or ui, or all) is selected.
 */
export function attachReceipt(event: string, fields: Record<string, string | number | boolean | null>): void {
  void pageHostClient().uiEvent({ level: 'debug', event: `composer.attach.${event}`, surface: 'chat', fields }).catch(() => undefined);
}

export function describeFiles(files: readonly File[]): Record<string, string | number> {
  return { files: files.length, types: files.map((file) => file.type || 'unknown').join(',').slice(0, 200), bytes: files.reduce((sum, file) => sum + file.size, 0) };
}
