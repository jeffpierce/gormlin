// The shell's half of keeping a secure page's text out of screen capture: its
// dialogs, its permission requests, and what the chrome shows of a secure tab
// on stage (address, popups it opened). The host numbers every browser state it sends (secure_text_seq) and
// keeps the window out of screen capture until the shell reports, by that
// number, that it painted a state with none of that text on screen
// (gormlin.browser.secure_text.v1). The report is made only from what is in
// the document after two animation frames, never from what the state says.
import type { BrowserJSDialog, BrowserViewState } from './browserClient';

/** Marks an element that shows a secure page's own text. */
export const SECURE_TEXT_ATTRIBUTE = 'data-secure-text';

/** Whether any secure page's text is in the document now. */
export function secureTextOnScreen(root: ParentNode = document): boolean {
  return root.querySelector(`[${SECURE_TEXT_ATTRIBUTE}]`) !== null;
}

function pending(dialog: BrowserJSDialog): BrowserJSDialog {
  return { ...dialog, message: '', default_text: '', origin: '', truncated: false, protection_pending: true, secure: false };
}

/**
 * A state older than one already applied may arrive late; its secure text
 * could reappear after the host was told it was gone. Such a state shows the
 * generic words for a dialog and leaves out a permission request.
 */
export function withoutStaleSecureText(view: BrowserViewState, newest: number): BrowserViewState {
  const seq = view.secure_text_seq ?? 0;
  if (seq === 0 || seq >= newest) return view;
  return {
    ...view,
    js_dialogs: (view.js_dialogs ?? []).map((d) => d.secure === true ? pending(d) : d),
    page_permissions: (view.page_permissions ?? []).filter((p) => p.secure !== true),
  };
}

export interface SecureTextReporter {
  /** Takes one state as it is applied; returns it with any stale text removed. */
  readonly accept: (view: BrowserViewState) => BrowserViewState;
  readonly dispose: () => void;
}

/**
 * Reports the newest state number once two frames after a state is applied
 * show no secure text in the document. While such text is on screen
 * nothing is reported, and the window stays out of screen capture.
 */
export function secureTextReporter(send: (seq: number) => void, onScreen: () => boolean = secureTextOnScreen,
  frame: (callback: () => void) => number = requestAnimationFrame, cancel: (id: number) => void = cancelAnimationFrame): SecureTextReporter {
  let newest = 0, reported = 0, pendingFrame: number | null = null, disposed = false;
  const check = (): void => {
    pendingFrame = frame(() => {
      pendingFrame = frame(() => {
        pendingFrame = null;
        if (disposed || newest <= reported || onScreen()) return;
        reported = newest;
        send(newest);
      });
    });
  };
  return {
    accept(view) {
      const out = withoutStaleSecureText(view, newest);
      newest = Math.max(newest, view.secure_text_seq ?? 0);
      if (pendingFrame !== null) cancel(pendingFrame);
      check();
      return out;
    },
    dispose() {
      disposed = true;
      if (pendingFrame !== null) cancel(pendingFrame);
      pendingFrame = null;
    },
  };
}
