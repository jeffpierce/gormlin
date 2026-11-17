import { useEffect, useMemo, useRef } from 'react';

/** Saved chat tabs that could not be reopened, and a saved tab list that could not be read, are tried again by
 * themselves when the conversation list next changes (a conversation moved, a message was accepted); nothing about
 * them is drawn in the chat. The whole saved list is read again only while no conversation is open, because that
 * read chooses the open conversation and must not take the person away from the one he is in. */
export function useSavedTabRetry(catalog: readonly unknown[], activeId: string | null, stateError: string,
  tabIds: readonly string[], retryState: () => Promise<void>, retryTab: (id: string) => Promise<void>): void {
  const trigger = useMemo(() => JSON.stringify(catalog), [catalog]);
  const seen = useRef(trigger);
  const running = useRef(false);
  useEffect(() => {
    if (seen.current === trigger) return;
    seen.current = trigger;
    if (running.current) return;
    const work = stateError ? (activeId === null ? [retryState()] : []) : tabIds.map((id) => retryTab(id));
    if (work.length === 0) return;
    running.current = true;
    void Promise.allSettled(work).finally(() => { running.current = false; });
  // The list moving is the trigger; the rest is read as it stands when it moves.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [trigger]);
  // A saved tab list that could not be read leaves the window with nothing in it, so that read is made again
  // by itself until it succeeds: a retry that exists only while the read is failing, a little further apart
  // each time. Nothing else would change to bring the list back.
  const retryStateRef = useRef(retryState);
  retryStateRef.current = retryState;
  useEffect(() => {
    if (!stateError || activeId !== null) return undefined;
    let stopped = false, delay = 500;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const attempt = (): void => {
      if (stopped) return;
      void retryStateRef.current().catch(() => undefined).finally(() => {
        if (stopped) return;
        delay = Math.min(delay * 2, 5000);
        timer = setTimeout(attempt, delay);
      });
    };
    timer = setTimeout(attempt, delay);
    return () => { stopped = true; if (timer !== undefined) clearTimeout(timer); };
  }, [stateError, activeId]);
}
