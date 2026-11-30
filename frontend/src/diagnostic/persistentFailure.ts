import type { UIEventInput, UISurface } from '../bridge/uiEventClient';

/** Detail attached to one failure: it identifies the streak and it is shown in the record. */
export type FailureDetail = Readonly<Record<string, string | number | boolean | null>>;

export interface PersistentFailureProbeOptions {
  /** The ui.event name this streak reports under. */
  readonly event: string;
  readonly surface?: UISurface;
  readonly conversation_id?: string;
  /** Where the record goes: the page reporter in the app, a collector in a test. */
  readonly report: (event: UIEventInput) => void;
  /** What this read's failure means, on every record (effect, recovery, ...). */
  readonly fields?: FailureDetail;
  /** Consecutive failures that make the streak report. Default 3. */
  readonly count?: number;
  /** Elapsed milliseconds that make the streak report. Default 30 s. */
  readonly durationMs?: number;
  /** Clock; injectable so a test crosses 30 s without waiting. */
  readonly now?: () => number;
}

export interface PersistentFailureProbe {
  /** Feed one failed attempt. True when this call emitted the streak's single warn. */
  fail(cause: string, detail?: FailureDetail): boolean;
  /** Feed one success. True when it ended a streak that had already warned. */
  ok(): boolean;
}

/**
 * A read failure that clears by itself is nobody's to act on, so it is not a WARN.
 * The same cause that keeps happening is a bug, so it is one WARN: on the third
 * consecutive failure, or after 30 s, whichever comes first. One record per streak:
 * later failures of that cause stay quiet, a success ends the streak, and a
 * different cause (or detail) starts a new one. A transient failure that clears
 * reports nothing, at any level.
 *
 * The duration is measured when a later failure arrives, not by a timer: a read
 * nobody retries cannot be shown to be persisting.
 */
export function createPersistentFailureProbe(options: PersistentFailureProbeOptions): PersistentFailureProbe {
  const count = options.count ?? 3;
  const durationMs = options.durationMs ?? 30_000;
  const now = options.now ?? Date.now;
  let streak = '';
  let attempts = 0;
  let since = 0;
  let reported = false;
  return {
    fail(cause, detail): boolean {
      const identity = JSON.stringify([cause, detail ?? null]);
      const at = now();
      if (identity !== streak) { streak = identity; attempts = 0; since = at; reported = false; }
      attempts += 1;
      if (reported || (attempts < count && at - since < durationMs)) return false;
      reported = true;
      options.report({ level: 'warn', event: options.event,
        ...(options.surface === undefined ? {} : { surface: options.surface }),
        ...(options.conversation_id === undefined ? {} : { conversation_id: options.conversation_id }),
        cause, fields: { ...options.fields, ...detail, attempts, for_ms: at - since } });
      return true;
    },
    ok(): boolean {
      const warned = reported;
      streak = ''; attempts = 0; since = 0; reported = false;
      return warned;
    },
  };
}
