import { attachReceipt, describeFiles } from './composerAttachReceipts';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { subscribePushedRead } from '../bridge/stateTopic';
import { useCallback, useRef, type MutableRefObject } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { ImageImportReply } from '../bridge/generated/imageImport.gen';
import type { BrowserViewState } from '../browser/browserControl';
import type { ConversationController } from './conversationControllerState';
import type { ComposerImage, ImageChooserCapture } from './composerTypes';
import type { ConversationJournal } from './useConversationJournal';
import { rebindCapture } from './viewerResume';

// The host (internal/imageimport) enforces the same per-file limit, 128 MiB (a 200 MP phone JPEG is 30-60 MB). An image has no smaller limit:
// the host scales a big photo to what the model takes after it arrives (internal/imageprep).
const MAX_FILE = 128 * 1024 * 1024;
const MAX_FILES = 8;
const MAX_TOTAL = 256 * 1024 * 1024;
const CHUNK = 256 * 1024;
type Announce = (level: 'polite' | 'assertive', text: string) => void;
type Update = (image: ComposerImage) => ComposerImage;
class StaleImport extends Error {}
const INTERRUPTED = 'The connection dropped while this was uploading. Tap Retry attachment to send it again.';

function uuid(prefix: string): string {
  return typeof globalThis.crypto?.randomUUID === 'function' ? globalThis.crypto.randomUUID() : `${prefix}-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}
function base64(bytes: Uint8Array): string {
  let text = ''; for (let index = 0; index < bytes.length; index += 1) text += String.fromCharCode(bytes[index]);
  return btoa(text);
}
function captureStillValid(item: ConversationController | undefined, capture: ImageChooserCapture): boolean {
  return item !== undefined && item.id === capture.controllerId && item.coordinate.conversation_id === capture.conversation_id
    && item.attachment?.attachment_id === capture.attachment_id && item.attachment.attachment_revision === capture.attachment_revision;
}
const mib = (bytes: number): string => `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
/** Whole-batch refusal: nothing is attached unless every file fits. Names the offending files. */
function refuseBatch(selected: readonly File[], existing: readonly ComposerImage[]): string | null {
  const oversized = selected.filter((file) => file.size > MAX_FILE);
  if (oversized.length > 0) {
    return `Nothing was attached. Too large: ${oversized.map((file) => `${file.name || 'Unnamed file'} (${mib(file.size)}, limit ${mib(MAX_FILE)})`).join(', ')}.`;
  }
  const empty = selected.filter((file) => file.size === 0);
  if (empty.length > 0) return `Nothing was attached. Empty: ${empty.map((file) => file.name || 'Unnamed file').join(', ')}.`;
  if (existing.length + selected.length > MAX_FILES) {
    return `Nothing was attached. A message takes at most ${MAX_FILES} files; this draft has ${existing.length} and you added ${selected.length}.`;
  }
  const total = existing.reduce((sum, image) => sum + image.size, 0) + selected.reduce((sum, file) => sum + file.size, 0);
  if (total > MAX_TOTAL) return `Nothing was attached. A message takes at most ${mib(MAX_TOTAL)} of files; these would make ${mib(total)}.`;
  return null;
}
function replyError(reply: ImageImportReply): { readonly message: string; readonly code?: string } {
  return { message: reply.error ?? reply.error_code ?? 'Attachment import failed.', ...(reply.error_code === undefined ? {} : { code: reply.error_code }) };
}
function errorMessage(error: unknown): string {
  if (typeof error === 'object' && error !== null && typeof (error as { message?: unknown }).message === 'string') return (error as { message: string }).message;
  return error instanceof Error && error.message !== '' ? error.message : 'Attachment import failed.';
}

export function useComposerImages(
  client: HostClient,
  journal: ConversationJournal,
  activeID: MutableRefObject<string | null>,
  ready: HostReady | null,
  browser: BrowserViewState,
  announce?: Announce,
) {
  const pageToken = useRef(uuid('page'));
  const queue = useRef(Promise.resolve());
  const { current, mutate } = journal;
  const captureChooser = useCallback((): ImageChooserCapture | null => {
    const id = activeID.current; const item = id === null ? undefined : current.current[id];
    const attachment = item?.attachment;
    if (ready?.image_import_available !== true || id === null || item === undefined || attachment == null) return null;
    return { controllerId: id, page_token: pageToken.current, conversation_id: item.coordinate.conversation_id,
      standing_agent_id: item.coordinate.standing_agent_id, head_id: item.coordinate.head_id, generation: item.coordinate.generation,
      surface_target_id: browser.target_id ?? '', surface_generation: browser.generation ?? 0,
      attachment_id: attachment.attachment_id, attachment_revision: attachment.attachment_revision, draft_id: uuid('draft') };
  }, [activeID, browser.generation, browser.target_id, current, ready]);
  const owned = useCallback((image: ComposerImage): boolean => {
    const item = current.current[image.capture.controllerId];
    return captureStillValid(item, image.capture) && item.images.some((entry) => entry.id === image.id && entry.requestId === image.requestId);
  }, [current]);
  const update = useCallback((image: ComposerImage, fn: Update): boolean => {
    if (!owned(image)) return false;
    mutate(image.capture.controllerId, (item) => !captureStillValid(item, image.capture) ? item : {
      ...item, images: item.images.map((entry) => entry.id === image.id && entry.requestId === image.requestId ? fn(entry) : entry),
    });
    return true;
  }, [mutate, owned]);
  // A run goes stale when the phone reconnects (the conversation gets a new attachment) or the user removes or sends the
  // file. For a file still in the draft the upload died with the old attachment: say so on screen with a Retry, and log it.
  const interrupted = useCallback((image: ComposerImage, uploadId: string | undefined): void => {
    const item = current.current[image.capture.controllerId];
    const saved = item?.images.find((entry) => entry.id === image.id && entry.requestId === image.requestId);
    const inDraft = saved !== undefined;
    reportActiveUIEvent({ level: inDraft ? 'warn' : 'info', event: 'composer.attach.upload_interrupted', surface: 'chat',
      conversation_id: image.capture.conversation_id, cause: inDraft ? 'attachment_changed' : 'removed_or_sent',
      fields: { module: 'shell.composer', decision: inDraft ? 'fail_with_retry' : 'discard', bytes: image.size, offset: saved?.offset ?? image.offset,
        had_upload: uploadId !== undefined, attachment_revision: image.capture.attachment_revision } });
    if (!inDraft) return;
    mutate(image.capture.controllerId, (latest) => ({ ...latest, images: latest.images.map((entry) =>
      entry.id === image.id && entry.requestId === image.requestId ? { ...entry, state: 'failed' as const, error: INTERRUPTED, errorCode: undefined } : entry) }));
    announce?.('assertive', `${image.filename} failed: ${INTERRUPTED}`);
  }, [announce, current, mutate]);
  const run = useCallback(async (image: ComposerImage): Promise<void> => {
    if (!owned(image)) { interrupted(image, undefined); return; }
    const coordinate = { page_token: image.capture.page_token, conversation_id: image.capture.conversation_id,
      attachment_id: image.capture.attachment_id, attachment_revision: image.capture.attachment_revision,
      draft_id: image.capture.draft_id };
    let uploadId: string | undefined;
    let terminal = false;
    let stale = false;
    try {
      if (!owned(image)) throw new StaleImport();
      const begin = await client.imageImport({ action: 'begin', ...coordinate, request_id: image.requestId, filename: image.filename, size: image.size });
      if (!owned(image)) { uploadId = begin.upload_id || undefined; throw new StaleImport(); }
      if (begin.state !== 'receiving' || begin.upload_id === '') throw replyError(begin);
      uploadId = begin.upload_id;
      update(image, (current) => ({ ...current, uploadId, offset: begin.offset, state: begin.state }));
      let offset = begin.offset;
      while (offset < image.size) {
        if (!owned(image)) throw new StaleImport();
        const bytes = new Uint8Array(await image.file.slice(offset, Math.min(offset + CHUNK, image.size)).arrayBuffer());
        if (!owned(image)) throw new StaleImport();
        const reply = await client.imageImport({ action: 'chunk', ...coordinate, upload_id: begin.upload_id, offset, data: base64(bytes) });
        if (!owned(image)) throw new StaleImport();
        if (reply.error !== undefined || reply.error_code !== undefined || reply.state !== 'receiving' || reply.offset !== offset + bytes.byteLength) throw replyError(reply);
        offset = reply.offset; update(image, (current) => ({ ...current, offset }));
      }
      if (!owned(image)) throw new StaleImport();
      const committed = await client.imageImport({ action: 'commit', ...coordinate, upload_id: begin.upload_id });
      if (!owned(image)) throw new StaleImport();
      if (committed.state === 'failed' || committed.state === 'aborted') throw replyError(committed);
      update(image, (current) => ({ ...current, state: committed.state, offset: committed.offset }));
      let status = committed;
      if (status.state === 'processing') {
        // The host reports the upload leaving processing as one event scoped to its id; nothing is polled. The wait is
        // bounded by the same 120 s deadline as before.
        status = await new Promise<typeof status>((resolve, reject) => {
          let stop: (() => void) | undefined; let done = false;
          const finish = (result: typeof status, failure?: unknown) => { if (done) return; done = true; clearTimeout(limit); stop?.(); if (failure !== undefined) reject(failure); else resolve(result); };
          const limit = setTimeout(() => { void readStatus(true); }, 120_000);
          const readStatus = async (finalRead = false) => {
            if (done) return;
            if (!owned(image)) { finish(status, new StaleImport()); return; }
            try {
              const next = await client.imageImport({ action: 'status', ...coordinate, upload_id: begin.upload_id });
              if (!owned(image)) { finish(status, new StaleImport()); return; }
              update(image, (current) => ({ ...current, state: next.state, offset: next.offset }));
              if (next.state !== 'processing' || finalRead) finish(next);
            } catch (cause) { finish(status, cause ?? new Error('The import status could not be read.')); }
          };
          stop = subscribePushedRead(client, 'image.import', () => readStatus(), { scope: begin.upload_id });
          if (done) stop();
        });
      }
      if (status.state !== 'ready' || status.attachment === undefined) throw replyError(status);
      terminal = true;
      update(image, (current) => ({ ...current, state: 'ready', canonical: status.attachment,
        width: status.width, height: status.height, offset: status.offset, error: undefined, errorCode: undefined }));
      announce?.('polite', `${image.filename} is ready to send.`);
    } catch (error: unknown) {
      stale = error instanceof StaleImport || !owned(image);
      if (stale) interrupted(image, uploadId);
      else {
        const message = errorMessage(error);
        terminal = false;
        const code = typeof (error as { code?: unknown } | null)?.code === 'string' ? (error as { code: string }).code : undefined;
        update(image, (current) => ({ ...current, state: 'failed', error: message, errorCode: code }));
        announce?.('assertive', `${image.filename} failed: ${message}`);
      }
    } finally {
      if (uploadId !== undefined && !terminal) {
        await client.imageImport({ action: 'abort', ...coordinate, upload_id: uploadId })
          .catch((cause: unknown) => attachReceipt('abort_failed', { cause: errorMessage(cause).slice(0, 120) }));
      }
    }
  }, [announce, client, interrupted, owned, update]);
  const enqueue = useCallback((image: ComposerImage) => {
    queue.current = queue.current.then(() => run(image)).catch(() => undefined);
  }, [run]);
  const addFiles = useCallback((files: readonly File[], picked: ImageChooserCapture | null): string | null => {
    if (picked === null) { attachReceipt('batch_dropped', { reason: 'no_capture', ...describeFiles(files) }); return null; }
    let capture = picked;
    const item = current.current[capture.controllerId];
    if (item === undefined || item.attachment == null) {
      const message = 'Nothing was attached because this chat is no longer open. Open it and attach the files again.';
      reportActiveUIEvent({ level: 'warn', event: 'composer.attach.batch_refused', surface: 'chat', conversation_id: capture.conversation_id,
        cause: 'chat_not_open', fields: { module: 'shell.composer', decision: 'refuse', ...describeFiles(files) } });
      announce?.('assertive', message); return message;
    }
    // The attachment moved (reconnect, reopen) between the pick and now: the files go to this chat's current draft.
    if (!captureStillValid(item, capture)) {
      const rebound = rebindCapture(capture, { ...item, attachment: item.attachment }, uuid('draft'));
      reportActiveUIEvent({ level: 'info', event: 'composer.attach.capture_rebound', surface: 'chat', conversation_id: rebound.conversation_id,
        cause: 'attachment_changed', fields: { module: 'shell.composer', decision: 'attach_to_current_draft',
          from_attachment_revision: capture.attachment_revision, to_attachment_revision: rebound.attachment_revision,
          same_attachment: capture.attachment_id === rebound.attachment_id, ...describeFiles(files) } });
      capture = rebound;
    }
    const selected = Array.from(files);
    const refusal = refuseBatch(selected, item.images);
    if (refusal !== null) { attachReceipt('batch_refused', { reason: refusal.slice(0, 120), ...describeFiles(selected) }); announce?.('assertive', refusal); return refusal; }
    attachReceipt('batch_accepted', describeFiles(selected));
    const added: ComposerImage[] = selected.map((file) => {
      const image: ComposerImage = { id: uuid('image'), file, fileSource: 'local', filename: file.name || 'Unnamed file', size: file.size,
        mediaType: file.type, capture: { ...capture, draft_id: uuid('draft') }, requestId: uuid('request'), offset: 0, state: 'receiving' };
      enqueue(image);
      return image;
    });
    if (added.length > 0) mutate(capture.controllerId, (latest) => captureStillValid(latest, capture)
      ? { ...latest, images: [...latest.images, ...added] } : latest);
    return null;
  }, [announce, current, enqueue, mutate]);
  const remove = useCallback((image: ComposerImage) => {
    mutate(image.capture.controllerId, (item) => ({ ...item, images: item.images.filter((entry) => entry.id !== image.id) }));
    if (image.uploadId !== undefined && (image.state === 'receiving' || image.state === 'processing')) {
      const c = image.capture; void client.imageImport({ action: 'abort', page_token: c.page_token, conversation_id: c.conversation_id,
        attachment_id: c.attachment_id, attachment_revision: c.attachment_revision, draft_id: c.draft_id, upload_id: image.uploadId }).catch(() => undefined);
    }
  }, [client, mutate]);
  const retry = useCallback((image: ComposerImage) => {
    const item = current.current[image.capture.controllerId];
    if (item === undefined || !item.images.some((entry) => entry.id === image.id && entry.requestId === image.requestId) || item.attachment == null) { announce?.('assertive', 'Retry is unavailable because its conversation attachment is closed.'); return; }
    const total = item.images.reduce((sum, entry) => sum + entry.size, 0);
    if (item.images.length > MAX_FILES || total > MAX_TOTAL || image.size > MAX_FILE) {
      announce?.('assertive', 'Retry is unavailable because the draft file limits were exceeded.'); return;
    }
    const capture: ImageChooserCapture = rebindCapture(image.capture, { ...item, attachment: item.attachment }, uuid('draft'));
    const next = { ...image, capture, requestId: uuid('request'), uploadId: undefined, offset: 0, state: 'receiving' as const, canonical: undefined, error: undefined, errorCode: undefined };
    mutate(image.capture.controllerId, (latest) => ({ ...latest, images: latest.images.map((entry) => entry.id === image.id ? next : entry) })); enqueue(next);
  }, [announce, current, enqueue, mutate]);
  return { captureChooser, addFiles, remove, retry };
}
