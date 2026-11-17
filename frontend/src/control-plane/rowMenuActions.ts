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

/** How long focus may wait on the controls' heading for the correction box to become usable. */
const STEER_WAIT_MS = 4000;

/**
 * Opens the worker controls inside scope and puts focus in their correction box once the live owner says the worker
 * can be steered; until then focus waits on the controls' heading. The box is watched for (it appears, or loses
 * disabled, when the owner's state arrives), not looked for on a timer; the watch ends after 4 s, when focus leaves
 * the heading or when the controls close. Nothing is sent.
 */
export function revealSteerInput(scope: ParentNode | null): boolean {
  const details = scope?.querySelector<HTMLDetailsElement>('[data-worker-controls] details') ?? null;
  if (details === null) return false;
  if (!details.open) details.open = true;
  const summary = details.querySelector<HTMLElement>('summary');
  summary?.focus();
  let finished = false;
  const finish = () => { finished = true; observer.disconnect(); clearTimeout(deadline); };
  const step = () => {
    if (finished) return;
    if (!details.isConnected || !details.open || document.activeElement !== summary) { finish(); return; }
    const box = details.querySelector<HTMLTextAreaElement>('textarea');
    if (box !== null && !box.disabled) { finish(); box.focus(); }
  };
  const observer = new MutationObserver(step);
  observer.observe(details, { childList: true, subtree: true, attributes: true, attributeFilter: ['disabled', 'open'] });
  const deadline = setTimeout(finish, STEER_WAIT_MS);
  setTimeout(step, 0);
  return true;
}
