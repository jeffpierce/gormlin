/**
 * chat.first_paint: the one UI event that tells the host the chat is on screen, so it can start restoring
 * browser tabs. It is sent once per page load, after the open chat's transcript is committed and a frame is
 * painted, or with outcome 'failed' and a cause when the chat cannot paint (so the host never waits on an error screen).
 */
export interface FirstPaintInput {
  readonly activeId: string | null;
  /** The active conversation's transcript has been read and put in state. */
  readonly hydrated: boolean;
  readonly messages: number;
  /** Saved-tab restore has finished (with or without an active tab). */
  readonly settled: boolean;
  /** The saved window state could not be read. */
  readonly stateError: string;
  /** Saved tabs that could not be reopened, with the reason shown for each. */
  readonly unavailable: readonly { readonly id: string; readonly reason: string }[];
}

export interface FirstPaintVerdict {
  readonly outcome: 'ok' | 'failed';
  readonly conversationId: string | null;
  readonly messages: number;
  readonly cause: string;
}

/** What the chat can say about its first paint now, or null while it is still loading. An empty hydrated chat is ok. */
export function firstPaintVerdict(i: FirstPaintInput): FirstPaintVerdict | null {
  if (i.activeId !== null && i.hydrated) return { outcome: 'ok', conversationId: i.activeId, messages: i.messages, cause: '' };
  const own = i.activeId === null ? undefined : i.unavailable.find((tab) => tab.id === i.activeId);
  // The active tab is restored first, so a tab that failed while none is shown is the one the person was waiting on.
  const failed = own ?? (i.activeId === null ? i.unavailable[0] : undefined);
  if (failed) return { outcome: 'failed', conversationId: failed.id, messages: 0, cause: failed.reason || 'conversation could not be reopened' };
  if (i.stateError) return { outcome: 'failed', conversationId: i.activeId, messages: 0, cause: i.stateError };
  if (i.activeId === null && i.settled) return { outcome: 'failed', conversationId: null, messages: 0, cause: 'no active conversation after restore' };
  return null;
}

export interface FirstPaintScheduler {
  /** Runs `run` on the next animation frame; returns a cancel. */
  frame(run: () => void): () => void;
  timer(run: () => void, ms: number): () => void;
}

export interface FirstPaintReport {
  readonly verdict: FirstPaintVerdict;
  /** 'frame': a frame was painted after the commit. 'timer': no frame ran (hidden window), the fallback fired. */
  readonly paint: 'frame' | 'timer';
}

/** A hidden window runs no animation frames; the host must not wait for one. */
export const firstPaintFallbackMs = 750;

export interface FirstPaintEmitter {
  /** Starts waiting for a painted frame; sends once ever. A second arm while one is pending or after sending does nothing. */
  arm(verdict: FirstPaintVerdict, send: (report: FirstPaintReport) => void): void;
  /** Stops a pending wait (the surface unmounted); a later arm may send. Does nothing after sending. */
  disarm(): void;
  sent(): boolean;
}

export function createFirstPaintEmitter(scheduler: FirstPaintScheduler): FirstPaintEmitter {
  let done = false;
  let cancels: Array<() => void> | null = null;
  const stop = (): void => { const pending = cancels; cancels = null; pending?.forEach((cancel) => cancel()); };
  return {
    arm(verdict, send) {
      if (done || cancels !== null) return;
      const fire = (paint: FirstPaintReport['paint']) => () => {
        if (done) return;
        done = true; stop();
        send({ verdict, paint });
      };
      // The commit has happened (this runs from an effect). The first frame callback runs before the paint, so the
      // nested one runs after the frame that drew this commit.
      const live: Array<() => void> = [];
      cancels = live;
      live.push(scheduler.timer(fire('timer'), firstPaintFallbackMs));
      live.push(scheduler.frame(() => { live.push(scheduler.frame(fire('frame'))); }));
    },
    disarm() { if (!done) stop(); },
    sent: () => done,
  };
}

export interface FirstPaintUIEvent {
  readonly level: 'info' | 'warn';
  readonly event: 'chat.first_paint';
  readonly surface: 'chat';
  readonly conversation_id?: string;
  readonly cause?: string;
  readonly fields: Readonly<Record<string, string | number | boolean | null>>;
}

/**
 * The UIEvent for one report, as client.uiEvent takes it. The host logs it as msg `chat.first_paint` with
 * conversation_id, cause (failed only) and ui.outcome, ui.conversation_id, ui.messages, ui.ms_since_navigation,
 * ui.ms_since_ready, ui.surface, ui.paint. A failure goes out at warn so it shows at the default log level.
 */
export function firstPaintEvent(report: FirstPaintReport, msSinceReady: number, surface: 'desktop' | 'browser_view',
  msSinceNavigation: number): FirstPaintUIEvent {
  const { verdict } = report;
  const failed = verdict.outcome === 'failed';
  return {
    level: failed ? 'warn' : 'info', event: 'chat.first_paint', surface: 'chat',
    ...(verdict.conversationId === null ? {} : { conversation_id: verdict.conversationId }),
    ...(failed ? { cause: verdict.cause } : {}),
    fields: { outcome: verdict.outcome, conversation_id: verdict.conversationId, messages: verdict.messages,
      ms_since_navigation: Math.round(msSinceNavigation), ms_since_ready: msSinceReady, surface, paint: report.paint },
  };
}
