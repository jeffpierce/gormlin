import { attachReceipt, describeFiles } from '../composerAttachReceipts';
import { clipboardFiles } from '../composerInterface';
import { recordDiagnosticMetadata } from '../../diagnostic/metadataRing';
import type { ImageChooserCapture } from '../composerTypes';

export interface PasteImageContext {
  readonly field: HTMLElement | null;
  readonly attachDisabled: boolean;
  readonly onAttach?: () => ImageChooserCapture | null;
  readonly onImageFiles?: (files: readonly File[], capture: ImageChooserCapture | null) => string | null;
  readonly onImagePasteFeedback?: (message: string | null) => void;
}

/** Pasted files become attachments. True when the paste was files (the field must not also paste them as text). */
export function pasteImages(event: ClipboardEvent, ctx: PasteImageContext): boolean {
  const data = event.clipboardData;
  if (data === null) return false;
  const files = clipboardFiles(data);
  recordDiagnosticMetadata('composer.paste.received', { focused: document.activeElement === ctx.field, files: files.length, text: data.types.includes('text/plain') });
  attachReceipt('paste_files', { ...describeFiles(files), clipboard_types: Array.from(data.types).join(',').slice(0, 200), clipboard_items: data.items.length, clipboard_files: data.files.length, attach_disabled: ctx.attachDisabled });
  if (files.length === 0) return false;
  event.preventDefault();
  if (ctx.attachDisabled) {
    ctx.onImagePasteFeedback?.('Pasting files is unavailable until Chat can import attachments.');
    return true;
  }
  const capture = ctx.onAttach?.() ?? null;
  if (capture === null) {
    ctx.onImagePasteFeedback?.('Open a conversation before pasting files.');
    return true;
  }
  ctx.onImagePasteFeedback?.(ctx.onImageFiles?.(files, capture) ?? null);
  return true;
}
