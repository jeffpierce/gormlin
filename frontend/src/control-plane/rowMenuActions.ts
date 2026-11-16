import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { ANNOUNCER_POLITE_ID } from '../shell/Announcer';
import { clipboardCause, clipboardFailureNotice, writeShellClipboard } from '../shell/ShellClipboardEffect';
import { publishShellContextMenuNotice } from '../shell/shellContextMenuNotice';

function announce(text: string): void {
  const region = typeof document === 'undefined' ? null : document.getElementById(ANNOUNCER_POLITE_ID);
  if (region === null) return;
  region.textContent = '';
  requestAnimationFrame(() => { region.textContent = text; });
}

/** Copies an id or command from a row menu through the shell's clipboard path; a refusal shows the shell's clipboard notice. */
export function copyFromRowMenu(text: string, what: string, surface: 'board' | 'jobs' | 'admin'): void {
  void writeShellClipboard({ request_id: crypto.randomUUID(), action: 'copy_text', text }).then(() => {
    publishShellContextMenuNotice(null);
    announce(`Copied ${what}.`);
  }, (error: unknown) => {
    const cause = clipboardCause(error);
    publishShellContextMenuNotice(clipboardFailureNotice('copy_text', cause));
    reportActiveUIEvent({ level: 'warn', event: 'row_menu.copy', surface, cause, fields: { what } });
  });
}

/** Opens a conversation for a row whose surface shows no error of its own for it; a failure shows as the shell notice. */
export function openFromRowMenu(open: (id: string) => Promise<void>, conversationId: string, surface: 'board' | 'jobs' | 'admin'): void {
  open(conversationId).catch((cause: unknown) => {
    const message = cause instanceof Error && cause.message ? cause.message : 'The conversation could not be opened.';
    publishShellContextMenuNotice(`Could not open the conversation. ${message}`);
    reportActiveUIEvent({ level: 'warn', event: 'row_menu.open_conversation', surface, conversation_id: conversationId, cause: message });
  });
}

/**
 * Opens the worker controls inside scope and puts focus in their correction box once the live owner says the worker
 * can be steered; until then focus waits on the controls' heading. Nothing is sent.
 */
export function revealSteerInput(scope: ParentNode | null): boolean {
  const details = scope?.querySelector<HTMLDetailsElement>('[data-worker-controls] details') ?? null;
  if (details === null) return false;
  if (!details.open) details.open = true;
  const summary = details.querySelector<HTMLElement>('summary');
  summary?.focus();
  const deadline = Date.now() + 4000;
  const step = () => {
    if (!details.isConnected || !details.open || document.activeElement !== summary) return;
    const box = details.querySelector<HTMLTextAreaElement>('textarea');
    if (box !== null && !box.disabled) { box.focus(); return; }
    if (Date.now() < deadline) setTimeout(step, 100);
  };
  setTimeout(step, 0);
  return true;
}
