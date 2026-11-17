import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { publishShellContextMenuNotice } from './shellContextMenuNotice';

export const ContextMenuLabel = {
  CopyMessage: 'Copy message',
  CopyMarkdown: 'Copy as Markdown',
  CopyCodeBlock: 'Copy code block',
  QuoteInReply: 'Quote in reply',
  SendAgain: 'Send again',
  QuoteSelection: 'Quote selection in reply',
  SelectMessage: 'Select message text',
  CopyInput: 'Copy input',
  CopyOutput: 'Copy output',
  OpenBrowser: "Open in Gormlin's Browser tab",
} as const;

export type ContextMenuItem = typeof ContextMenuLabel[keyof typeof ContextMenuLabel];
export interface ContextMenuTarget {
  readonly token: number;
  readonly surface: 'editable' | 'link' | 'tool_row' | 'chat_message' | 'code_block' | 'image' | 'empty';
  readonly labels: readonly ContextMenuItem[];
  readonly message: HTMLElement | null;
  readonly code: HTMLElement | null;
  readonly tool: HTMLElement | null;
  readonly linkHref: string | null;
  readonly editable: HTMLElement | null;
  readonly selectedText: string;
  readonly failed: boolean;
}

export interface ContextMenuCommand {
  readonly token: number;
  readonly index: number;
}

declare global {
  interface Window {
    __gormlinNativeMenuSurface?: (token: number, labels: readonly string[]) => void;
  }
}

// Resolved at click time with closest(), so nothing walks the DOM while a reply streams.
const EDITABLE_SELECTOR = 'input:not([type="button"]):not([type="submit"]):not([type="reset"]):not([type="image"]):not([type="hidden"]):not([type="checkbox"]):not([type="radio"]):not([type="file"]), textarea, [contenteditable]:not([contenteditable="false"]), [role="textbox"]';

let tokenSequence = 0;
let lastMenuTarget: ContextMenuTarget | null = null;

function nextToken(): number {
  tokenSequence = tokenSequence >= 2_147_483_647 ? 1 : tokenSequence + 1;
  return tokenSequence;
}

function elementTarget(target: EventTarget | null): Element | null {
  if (target instanceof Element) return target;
  if (target instanceof Node) return target.parentElement;
  return null;
}

function selectionInside(message: HTMLElement | null): string {
  if (message === null) return '';
  const selection = window.getSelection();
  if (selection === null || selection.isCollapsed || selection.rangeCount === 0) return '';
  const range = selection.getRangeAt(0);
  if (!message.contains(range.startContainer) || !message.contains(range.endContainer)) return '';
  return selection.toString();
}

// Only a web link gets "Open in Gormlin's Browser tab"; a local file link
// opens through its own click, which the host checks first.
function safeLinkHref(anchor: Element | null): string | null {
  if (!(anchor instanceof HTMLAnchorElement)) return null;
  const raw = anchor.href;
  try {
    const url = new URL(raw, document.baseURI);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
  } catch {
    return null;
  }
}

function makeTarget(event: MouseEvent): ContextMenuTarget {
  const target = elementTarget(event.target);
  const token = nextToken();
  const editable = target?.closest<HTMLElement>(EDITABLE_SELECTOR) ?? null;
  const anchor = target?.closest('a[href]') ?? null;
  const linkHref = safeLinkHref(anchor);
  const image = target?.closest<HTMLElement>('img') ?? null;
  const tool = target?.closest<HTMLElement>('[data-context-menu-tool-call-id]') ?? null;
  const message = target?.closest<HTMLElement>('[data-context-menu-message-id]') ?? null;
  const selectedText = selectionInside(message);
  const code = selectedText === '' ? target?.closest<HTMLElement>('pre') ?? null : null;
  let surface: ContextMenuTarget['surface'] = 'empty';
  let labels: ContextMenuItem[] = [];
  if (editable !== null) {
    surface = 'editable';
  } else if (linkHref !== null) {
    surface = 'link';
    labels = [ContextMenuLabel.OpenBrowser];
  } else if (tool !== null) {
    surface = 'tool_row';
    labels = [ContextMenuLabel.CopyInput, ContextMenuLabel.CopyOutput];
  } else if (image !== null) {
    surface = 'image';
  } else if (message !== null) {
    surface = 'chat_message';
    if (selectedText !== '') {
      labels = [ContextMenuLabel.QuoteSelection, ContextMenuLabel.SelectMessage];
    } else {
      labels = [ContextMenuLabel.CopyMessage, ContextMenuLabel.CopyMarkdown];
      if (code !== null) labels.push(ContextMenuLabel.CopyCodeBlock);
      labels.push(ContextMenuLabel.QuoteInReply);
      if (message.dataset.contextMenuFailed === 'true') labels.push(ContextMenuLabel.SendAgain);
    }
  } else if (code !== null) {
    surface = 'code_block';
    labels = [ContextMenuLabel.CopyCodeBlock];
  }
  return { token, surface, labels, message, code, tool, linkHref, editable, selectedText,
    failed: message?.dataset.contextMenuFailed === 'true' };
}

export function installShellContextMenuSurface(): () => void {
  const handler = (event: MouseEvent): void => {
    const target = makeTarget(event);
    lastMenuTarget = target;
    const nativePost = window.__gormlinNativeMenuSurface;
    if (typeof nativePost !== 'function') {
      publishShellContextMenuNotice('Gormlin could not open its context menu. Reload the shell and try again.');
      reportActiveUIEvent({ level: 'warn', event: 'shell.context_menu.surface.post', surface: 'shell',
        operation_id: `context-menu-${target.token}`, cause: 'native_menu_surface_unavailable',
        fields: { token: target.token, surface: target.surface, item_count: target.labels.length } });
      return;
    }
    try {
      nativePost(target.token, target.labels);
    } catch {
      publishShellContextMenuNotice('Gormlin could not send the context-menu request. Right-click again to retry.');
      reportActiveUIEvent({ level: 'warn', event: 'shell.context_menu.surface.post', surface: 'shell',
        operation_id: `context-menu-${target.token}`, cause: 'native_menu_surface_rejected',
        fields: { token: target.token, surface: target.surface, item_count: target.labels.length } });
    }
  };
  document.addEventListener('contextmenu', handler, true);
  return () => document.removeEventListener('contextmenu', handler, true);
}

export function matchingContextMenuTarget(command: ContextMenuCommand): ContextMenuTarget | null {
  return lastMenuTarget?.token === command.token ? lastMenuTarget : null;
}

