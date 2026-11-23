import { useEffect, useRef } from 'react';
import type { HostClient } from '../bridge/client';
import { Schema } from '../bridge/schemaNames';
import { clipboardCause, clipboardFailureNotice, writeShellClipboard } from './ShellClipboardEffect';
import { publishShellContextMenuNotice } from './shellContextMenuNotice';
import { sendAgain } from './messageActions';
import { COMPOSER_QUOTE_EVENT, prependQuote } from './composer/composerQuote';
import { ContextMenuLabel, installShellContextMenuSurface, matchingContextMenuTarget, type ContextMenuCommand, type ContextMenuItem, type ContextMenuTarget } from './contextMenuSurface';

export interface ShellContextMenuOptions {
  readonly openLink: (url: string) => void;
  /** Sends to the named conversation, or to the active chat tab when none is named. */
  readonly send: (text: string, interrupt: boolean, conversationId?: string) => string | null;
}

interface CommandEvent { readonly schema_version: string; readonly payload: Record<string, unknown> }

function commandOf(event: CommandEvent): ContextMenuCommand | null {
  if (event.schema_version !== Schema.ShellContextMenuCommand) return null;
  const token = event.payload.token;
  const index = event.payload.index;
  return Number.isSafeInteger(token) && Number(token) > 0 && Number.isSafeInteger(index) && Number(index) >= 0
    ? { token: Number(token), index: Number(index) } : null;
}

function noticeForCause(cause: unknown): string | null {
  if (cause === 'surface_missing' || cause === 'surface_stale' || cause === 'menu_item_add_failed'
    || cause === 'menu_model_unavailable')
    return 'Gormlin could not add the context-menu items. Right-click again to retry.';
  if (cause === 'image_save_unavailable') return 'Gormlin could not start saving this image. Right-click again to retry.';
  return null;
}

function requestID(token: number, index: number): string {
  return `shell-context-menu-${token}-${index}`;
}

function menuOperationID(token: number, index: number): string {
  return `context-menu-${token}-${index}`;
}

function report(client: HostClient, command: ContextMenuCommand, label: string, performed: boolean, cause: string): void {
  void client.uiEvent({ level: 'info', event: 'shell.context_menu.command', surface: 'shell',
    operation_id: menuOperationID(command.token, command.index), cause,
    fields: { token: command.token, index: command.index, item_label: label, performed,
      decision: performed ? 'performed' : 'not_performed' } }).catch(() => undefined);
}

function isClipboardLabel(label: string): boolean {
  return label === ContextMenuLabel.CopyMessage || label === ContextMenuLabel.CopyMarkdown
    || label === ContextMenuLabel.CopyCodeBlock || label === ContextMenuLabel.CopyInput
    || label === ContextMenuLabel.CopyOutput;
}

async function releaseUnperformedClipboard(client: HostClient, command: ContextMenuCommand,
  label: string): Promise<void> {
  if (!isClipboardLabel(label)) return;
  try {
    await client.clipboardResult({ request_id: requestID(command.token, command.index),
      action: 'copy_text', outcome: 'failed', cause: 'clipboard_write_failed' });
  } catch { /* the command receipt below retains why the action could not run */ }
}

function currentText(element: HTMLElement | null, selector: string): string {
  if (element === null) return '';
  const content = element.matches(selector) ? element : element.querySelector<HTMLElement>(selector);
  return content?.innerText ?? '';
}

/** The reply as rendered: its markdown blocks only, without thinking text or tool rows. */
function replyText(target: ContextMenuTarget): string {
  const message = target.message;
  if (message === null) return '';
  const blocks = Array.from(message.querySelectorAll<HTMLElement>('.gormlinTranscriptMarkdown'))
    .filter((block) => block.closest('[data-context-menu-tool-call-id]') === null);
  return blocks.map((block) => block.innerText.trim()).filter((text) => text !== '').join('\n\n');
}

function messageText(target: ContextMenuTarget): string {
  return target.message?.dataset.contextMenuMarkdown ?? currentText(target.message, '[data-context-menu-message-content]');
}

function quoteIntoComposer(target: ContextMenuTarget, text: string): boolean {
  const pane = target.message?.closest<HTMLElement>('[data-context-menu-pane]');
  const localComposer = pane?.querySelector<HTMLElement>('[data-context-menu-composer]');
  const composer = localComposer ?? Array.from(document.querySelectorAll<HTMLElement>('[data-context-menu-composer]'))
    .find((candidate) => candidate.getClientRects().length > 0);
  if (composer === undefined || composer === null || !composer.isConnected) return false;
  const quoted = text.split(/\r?\n/).map((line) => `> ${line}`).join('\n');
  if (!(composer instanceof HTMLTextAreaElement)) {
    // The editor field takes the quote through its own event: it serializes its document and sets the draft.
    if (composer.getAttribute('aria-disabled') === 'true') return false;
    composer.dispatchEvent(new CustomEvent(COMPOSER_QUOTE_EVENT, { detail: quoted }));
    return true;
  }
  if (composer.disabled) return false;
  const next = prependQuote(composer.value, quoted);
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set?.call(composer, next);
  composer.dispatchEvent(new Event('input', { bubbles: true }));
  composer.focus();
  composer.setSelectionRange(next.length, next.length);
  return true;
}
function selectMessage(target: ContextMenuTarget): boolean {
  let content = target.message?.querySelector<HTMLElement>('[data-context-menu-message-content]') ?? null;
  if (content === null || content.getClientRects().length === 0)
    content = target.message?.querySelector<HTMLElement>('.toolCallRow__summary') ?? target.message;
  if (content === null || content === undefined || !content.isConnected) return false;
  const selection = window.getSelection();
  if (selection === null) return false;
  const range = document.createRange();
  range.selectNodeContents(content);
  selection.removeAllRanges();
  selection.addRange(range);
  return true;
}

function textFor(target: ContextMenuTarget, label: ContextMenuItem): string | null {
  switch (label) {
    case ContextMenuLabel.CopyMessage: return replyText(target) || currentText(target.message, '[data-context-menu-message-content]') || messageText(target);
    case ContextMenuLabel.CopyMarkdown: return messageText(target);
    case ContextMenuLabel.CopyCodeBlock: return target.code?.innerText ?? null;
    case ContextMenuLabel.CopyInput: return target.tool?.dataset.contextMenuInput ?? '';
    case ContextMenuLabel.CopyOutput: return target.tool?.dataset.contextMenuOutput ?? '';
    default: return null;
  }
}

async function copyText(client: HostClient, command: ContextMenuCommand, label: ContextMenuItem, text: string): Promise<void> {
  const clipboardRequestID = requestID(command.token, command.index);
  try {
    // A clipboard write that never settles (for example a permission prompt nobody
    // answers) must surface as a failure, not leave the action silently pending.
    let timer: ReturnType<typeof setTimeout> | undefined;
    const timeout = new Promise<never>((_, reject) => {
      timer = setTimeout(() => reject(new DOMException('The clipboard did not respond in time.', 'TimeoutError')), 4_000);
    });
    try {
      await Promise.race([writeShellClipboard({ request_id: clipboardRequestID, action: 'copy_text', text }), timeout]);
    } finally { clearTimeout(timer); }
  } catch (error) {
    const cause = clipboardCause(error);
    try {
      await client.clipboardResult({ request_id: clipboardRequestID, action: 'copy_text', outcome: 'failed', cause });
    } catch { /* the UI event below retains the failure when the result route is unavailable */ }
    publishShellContextMenuNotice(clipboardFailureNotice('copy_text', cause));
    report(client, command, label, false, cause);
    return;
  }
  try {
    await client.clipboardResult({ request_id: clipboardRequestID, action: 'copy_text', outcome: 'ok' });
    publishShellContextMenuNotice(null);
    report(client, command, label, true, 'clipboard_write_completed');
  } catch {
    publishShellContextMenuNotice('Clipboard action completed, but Gormlin could not record its result.');
    report(client, command, label, false, 'clipboard_result_unavailable');
  }
}

async function execute(client: HostClient, options: ShellContextMenuOptions, command: ContextMenuCommand,
  target: ContextMenuTarget, label: ContextMenuItem): Promise<void> {
  const text = textFor(target, label);
  if (text !== null) {
    await copyText(client, command, label, text);
    return;
  }
  if (label === ContextMenuLabel.OpenBrowser && target.linkHref !== null) {
    options.openLink(target.linkHref);
    report(client, command, label, true, 'browser_tab_open_requested');
    return;
  }
  if (label === ContextMenuLabel.QuoteInReply) {
    const quote = replyText(target) || currentText(target.message, '[data-context-menu-message-content]') || messageText(target);
    const performed = quoteIntoComposer(target, quote);
    if (!performed) publishShellContextMenuNotice('Could not insert the quote in the composer.');
    report(client, command, label, performed, performed ? 'quote_inserted' : 'composer_unavailable');
    return;
  }
  if (label === ContextMenuLabel.QuoteSelection) {
    const performed = target.selectedText !== '' && quoteIntoComposer(target, target.selectedText);
    if (!performed) publishShellContextMenuNotice('Could not insert the selected text in the composer.');
    report(client, command, label, performed, performed ? 'quote_inserted' : 'selection_or_composer_unavailable');
    return;
  }
  if (label === ContextMenuLabel.SelectMessage) {
    const performed = selectMessage(target);
    if (!performed) publishShellContextMenuNotice('Could not select this message text.');
    report(client, command, label, performed, performed ? 'message_text_selected' : 'message_unavailable');
    return;
  }
  if (label === ContextMenuLabel.SendAgain && target.failed) {
    const source = messageText(target);
    if (source === '') {
      publishShellContextMenuNotice('The failed message has no text to send again.');
      report(client, command, label, false, 'failed_message_text_unavailable');
      return;
    }
    try {
      // A failed message in a Board pane goes again to that pane's conversation, not to the active chat tab.
      const paneConversation = target.message?.closest<HTMLElement>('[data-board-pane-conversation]')?.dataset.boardPaneConversation;
      const requestID = sendAgain(source, (text, interrupt) => options.send(text, interrupt, paneConversation));
      if (!requestID) {
        publishShellContextMenuNotice('Gormlin could not send this message again. Check the Chat composer and try again.');
        report(client, command, label, false, 'normal_send_path_refused');
        return;
      }
      report(client, command, label, true, 'normal_send_path_accepted');
    } catch {
      publishShellContextMenuNotice('Could not send this message again.');
      report(client, command, label, false, 'normal_send_path_failed');
    }
    return;
  }
  publishShellContextMenuNotice('This context-menu action is no longer available. Open the menu again.');
  report(client, command, label, false, 'item_target_unavailable');
}

export function useShellContextMenu(client: HostClient, options: ShellContextMenuOptions): void {
  const latest = useRef(options);
  latest.current = options;
  useEffect(() => {
    if (typeof document === 'undefined') return undefined;
    const removeSurfaceListener = installShellContextMenuSurface();
    const unsubscribe = client.subscribeEvents((event) => {
      if (event.schema_version === Schema.ShellContextMenuNotice) {
        publishShellContextMenuNotice(noticeForCause(event.payload.cause));
        return;
      }
      const command = commandOf(event);
      if (command === null) return;
      const target = matchingContextMenuTarget(command);
      void client.uiEvent({ level: 'info', event: 'shell.context_menu.command.received', surface: 'shell',
        operation_id: menuOperationID(command.token, command.index), cause: target === null ? 'target_missing' : 'target_matched',
        fields: { token: command.token, index: command.index, has_focus: document.hasFocus(),
          visibility: document.visibilityState } }).catch(() => undefined);
      if (target === null) {
        const label = typeof event.payload.item_label === 'string' ? event.payload.item_label : 'not reported';
        void releaseUnperformedClipboard(client, command, label);
        report(client, command, label, false, 'stale_command_target');
        return;
      }
      const label = target.labels[command.index];
      if (label === undefined) {
        const reportedLabel = typeof event.payload.item_label === 'string' ? event.payload.item_label : 'not reported';
        void releaseUnperformedClipboard(client, command, reportedLabel);
        report(client, command, reportedLabel, false, 'menu_item_index_unavailable');
        return;
      }
      void execute(client, latest.current, command, target, label);
    });
    return () => { unsubscribe(); removeSurfaceListener(); };
  }, [client]);
}
