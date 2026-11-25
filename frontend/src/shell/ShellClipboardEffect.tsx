import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { Schema } from '../bridge/schemaNames';
import type { ClipboardAction, ClipboardCause, ClipboardOutcomeEvent, ClipboardRequestEvent } from '../bridge/generated/clipboard.gen';
import { subscribeShellContextMenuNotice } from './shellContextMenuNotice';
import './ShellClipboardEffect.css';

export type ClipboardRequest = ClipboardRequestEvent;

export function clipboardCause(error: unknown): ClipboardCause {
  if (error && typeof error === 'object') {
    const value = error as { name?: unknown };
    const allowed: readonly ClipboardCause[] = ['NotAllowedError', 'SecurityError', 'DataError', 'TypeError', 'InvalidStateError', 'AbortError', 'TimeoutError', 'UnknownError', 'ClipboardError', 'clipboard_api_unavailable'];
    const hit = allowed.find((name) => name === value.name);
    if (hit !== undefined) return hit;
  }
  return 'ClipboardError';
}

export async function writeShellClipboard(request: ClipboardRequest): Promise<void> {
  if (request.action === 'copy_text') {
    if (!navigator.clipboard?.writeText) throw new DOMException('Text clipboard writing is unavailable.', 'NotAllowedError');
    await navigator.clipboard.writeText(request.text ?? '');
    return;
  }
  if (!navigator.clipboard?.write || typeof ClipboardItem === 'undefined') {
    throw new DOMException('Image clipboard writing is unavailable.', 'NotAllowedError');
  }
  // Write FIRST with a promise-valued item, then produce the PNG. Chromium only
  // writes for a focused document; awaiting the fetch and conversion before
  // calling write() is the documented way to lose that window.
  await navigator.clipboard.write([new ClipboardItem({ 'image/png': pngFrom(request.src ?? '') })]);
}

async function pngFrom(src: string): Promise<Blob> {
  const response = await fetch(src);
  if (!response.ok) throw new Error(`The image could not be read (${response.status}).`);
  const blob = await response.blob();
  if (blob.type.toLowerCase() === 'image/png') return blob;
  const bitmap = await createImageBitmap(blob);
  try {
    const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
    const context = canvas.getContext('2d');
    if (!context) throw new Error('Image conversion is unavailable.');
    context.drawImage(bitmap, 0, 0);
    return await canvas.convertToBlob({ type: 'image/png' });
  } finally {
    bitmap.close();
  }
}

export function clipboardFailureNotice(action: ClipboardAction, cause: string): string {
  const subject = action === 'copy_image' ? 'the image' : 'the text';
  const reason: Record<string, string> = {
    NotAllowedError: 'The browser did not allow the clipboard write.',
    SecurityError: 'The browser blocked the clipboard write.',
    DataError: 'The image data could not be written.',
    TypeError: 'Gormlin could not prepare the clipboard data.',
    InvalidStateError: 'The clipboard is not ready.',
    AbortError: 'The clipboard write was interrupted.',
    TimeoutError: 'The clipboard did not respond in time.',
    clipboard_api_unavailable: 'Clipboard writing is unavailable in this view.',
    download_image_no_result: 'The image could not be downloaded.',
    png_encoding_unavailable: 'The image could not be converted to PNG.',
    png_too_large: 'The image is larger than 128 MiB as PNG.',
    image_unavailable: 'The image could not be downloaded.',
    image_too_large: 'The image is larger than 128 MiB as PNG.',
    renderer_effect_unavailable: 'The browser could not start this clipboard action.',
    stale_command_target: 'The context-menu target changed before this action could run.',
  };
  return `Could not copy ${subject} to the clipboard. ${reason[cause] ?? 'The clipboard operation failed.'}`;
}

/** Runs host-published menu actions inside the shell document and reports each outcome. */
export function ShellClipboardEffect({ client }: { readonly client: HostClient }) {
  const [notice, setNotice] = useState<string | null>(null);
  useEffect(() => {
    const unsubscribeNotice = subscribeShellContextMenuNotice(setNotice);
    const unsubscribe = client.subscribeEvents((event) => {
    if (event.schema_version === Schema.ClipboardOutcome) {
      const outcome = event.payload as unknown as ClipboardOutcomeEvent;
      {
        if (outcome.cause === 'stale_command_target' || outcome.cause === 'menu_item_index_unavailable') return;
        setNotice(outcome.outcome === 'ok' ? null
          : clipboardFailureNotice(outcome.action, outcome.cause));
      }
      return;
    }
    if (event.schema_version !== Schema.ClipboardRequest) return;
    const request = event.payload as unknown as ClipboardRequest;
    void (async () => {
      let result: { outcome: 'ok' | 'failed'; cause?: ClipboardCause };
      try {
        await writeShellClipboard(request);
        result = { outcome: 'ok' };
      } catch (error: unknown) {
        result = { outcome: 'failed', cause: clipboardCause(error) };
      }
      try {
        await client.clipboardResult({ request_id: request.request_id, action: request.action, ...result });
        setNotice(result.outcome === 'ok' ? null : clipboardFailureNotice(request.action, result.cause ?? 'clipboard_write_failed'));
      } catch {
        setNotice(result.outcome === 'ok'
          ? 'Clipboard action completed, but Gormlin could not record its result.'
          : `${clipboardFailureNotice(request.action, result.cause ?? 'clipboard_write_failed')} Gormlin could not record its result.`);
      }
    })();
    });
    return () => { unsubscribe(); unsubscribeNotice(); };
  }, [client]);
  if (!notice) return null;
  return <div className="shellClipboardNotice" role="alert">{notice}<button type="button" onClick={() => setNotice(null)}>Dismiss</button></div>;
}
