// The shell's half of keeping a secure page's text out of screen capture: its
// dialogs, its permission requests, and what the chrome shows of a secure tab
// on stage (address, popups it opened). The host numbers every browser state it sends (secure_text_seq) and
// keeps the window out of screen capture until the shell reports, by that
// number, that it painted a state with none of that text on screen
// (gormlin.browser.secure_text.v1). The report is made only from what is in
// the document after two animation frames, never from what the state says.
import type { BrowserViewState } from './browserClient';

/** Marks an element that shows a secure page's own text. */
export const SECURE_TEXT_ATTRIBUTE = 'data-secure-text';

/** Whether any secure page's text is in the document now. */
export function secureTextOnScreen(root: ParentNode = document): boolean {
  return root.querySelector(`[${SECURE_TEXT_ATTRIBUTE}]`) !== null;
}

export interface SecureTextReporter {
  /**
   * Takes one state, posted or replied, in the order it arrived. Returns 0
   * when it is the newest so far or has no number (an older host), otherwise
   * the newer number that overtook it. The host may already have been told
   * that the newer state shows no secure text, and drawing an older page again
   * would not put the window back out of capture, so its page is not applied.
   */
  readonly accept: (view: BrowserViewState) => number;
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
      const seq = view.secure_text_seq ?? 0;
      const overtakenBy = seq !== 0 && seq < newest ? newest : 0;
      newest = Math.max(newest, seq);
      if (pendingFrame !== null) cancel(pendingFrame);
      check();
      return overtakenBy;
    },
    dispose() {
      disposed = true;
      if (pendingFrame !== null) cancel(pendingFrame);
      pendingFrame = null;
    },
  };
}
