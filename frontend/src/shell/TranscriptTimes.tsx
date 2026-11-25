import { memo, useEffect, useState } from 'react';
import { elapsedBetween, formatClock, formatDuration, formatFullDate } from './transcriptTiming';
import { ensureHostClock, hostNow } from './hostClock';
import './a11y.css';
import './TranscriptTimes.css';

/*
 * Times on transcript rows. Every clock time is a real <time> element with the
 * full date as its title; the spoken form comes from the row's own label (tool
 * rows) or the visually-hidden words here, never from CSS. The only thing that
 * ticks is LiveElapsed, and it owns its own state: one small leaf re-renders
 * once a second, never the transcript list around it.
 */

/** The clock time a row (or the turn's first row) began. */
export const MessageTime = memo(function MessageTime({ createdAt, seconds = false }: { readonly createdAt?: string; readonly seconds?: boolean }) {
  const clock = formatClock(createdAt, seconds);
  if (clock === '') return null;
  return <time className="gormlinTranscript__time" dateTime={createdAt} title={formatFullDate(createdAt)}>{clock}</time>;
});

/** A message of nothing but tool rows that each show their own start time needs no heading time (it would say the same thing twice). */
export function onlyTimedToolRows(message: { readonly segments: ReadonlyArray<{ readonly kind: string; readonly toolCall?: unknown }> }): boolean {
  return message.segments.length > 0 && message.segments.every((segment) => {
    const call = segment.kind === 'tool-call' ? segment.toolCall as { kind?: string; startedAt?: string } | undefined : undefined;
    return call?.kind === 'live-tool-call' && typeof call.startedAt === 'string' && call.startedAt !== '';
  });
}

/** A running counter, whole seconds, ticking at most once a second. Hidden from assistive tech: the row says it is running.
 * `startedAt` is the host's instant, so "now" is the host's now (hostNow), not this page's clock: a phone whose clock differs still counts true. */
export const LiveElapsed = memo(function LiveElapsed({ startedAt, className }: { readonly startedAt: string; readonly className?: string }) {
  const start = Date.parse(startedAt);
  const [now, setNow] = useState(() => hostNow());
  useEffect(() => {
    let alive = true;
    setNow(hostNow());
    void ensureHostClock().then(() => { if (alive) setNow(hostNow()); });
    const timer = setInterval(() => setNow(hostNow()), 1000);
    return () => { alive = false; clearInterval(timer); };
  }, [start]);
  return <span className={className} aria-hidden="true">{formatDuration(Math.max(0, now - start), true)}</span>;
});

/** How long a turn took (finished) or has been running (live), beside the turn's start time. */
export const TurnDuration = memo(function TurnDuration({ createdAt, endedAt, running }: { readonly createdAt?: string; readonly endedAt?: string; readonly running?: boolean }) {
  const took = elapsedBetween(createdAt, endedAt);
  if (took !== undefined) {
    return <span className="gormlinTranscript__turnTime" title="How long this turn took">
      <span className="gormlin-visually-hidden">Turn took </span>{formatDuration(took)}
    </span>;
  }
  if (running === true && createdAt !== undefined && createdAt !== '' && Number.isFinite(Date.parse(createdAt))) {
    return <span className="gormlinTranscript__turnTime" title="How long this turn has been running">
      <span className="gormlin-visually-hidden">Turn running</span><LiveElapsed startedAt={createdAt} />
    </span>;
  }
  return null;
});
