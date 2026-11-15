import { useEffect, useRef, useState, type ReactElement } from 'react';
import type { HostClient } from '../bridge/client';
import type { JobAction, JobStatus, JobTarget } from '../bridge/generated/jobs.gen';
import { actionKind, actionMessage } from './jobActionText';

// The immutable receipt distinguishes copied anchors from separate controls,
// including distinct principals or conflicting evidence for one command.
const actionId = (action: JobAction): string => JSON.stringify(action.receipt);
const messageOf = (cause: unknown): string => {
  if (typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' && cause.message) return cause.message;
  return 'The host could not read action history.';
};

interface Props {
  readonly client: HostClient | undefined;
  readonly target: JobTarget;
  readonly status: JobStatus | null;
  readonly current: boolean;
  readonly refresh: () => void;
}

/** Older pages are explicit observations for one attempt. A new action resets
 * paging to the latest page, so moving page boundaries cannot silently hide an
 * action between the refreshed latest page and already-loaded older pages. */
export function JobActionHistory({ client, target, status, current, refresh }: Props): ReactElement {
  const [latest, setLatest] = useState<readonly JobAction[]>([]);
  const [older, setOlder] = useState<readonly JobAction[]>([]);
  const [next, setNext] = useState('');
  const [observed, setObserved] = useState(false);
  const [loading, setLoading] = useState(false);
  const [pageError, setPageError] = useState('');
  const [notice, setNotice] = useState('');
  const [incomplete, setIncomplete] = useState(false);
  const first = useRef<string | null>(null);
  const generation = useRef(0);
  const seenCursors = useRef(new Set<string>());
  const latestFirst = status && !status.actions_error ? (status.actions[0] ? actionId(status.actions[0]) : '') : null;
  const currentFirst = useRef(latestFirst);
  currentFirst.current = latestFirst;

  useEffect(() => {
    generation.current += 1;
    first.current = null;
    seenCursors.current = new Set();
    setLatest([]); setOlder([]); setNext(''); setObserved(false); setLoading(false); setPageError(''); setNotice(''); setIncomplete(false);
    return () => { generation.current += 1; };
  }, [client, target.job_id, target.job_attempt_id]);

  useEffect(() => {
    if (!status || !current) return;
    if (status.actions_error) return;
    const actions = status.actions ?? [];
    const newest = actions.length ? actionId(actions[0]) : '';
    if (first.current !== newest) {
      const changed = first.current !== null;
      generation.current += 1;
      first.current = newest;
      seenCursors.current = new Set();
      setOlder([]); setNext(status.actions_next_cursor ?? ''); setLoading(false); setPageError('');
      if (changed) setNotice('New actions arrived. Showing the latest history; load older actions again to continue.');
    }
    setLatest(actions); setObserved(true);
    setIncomplete(Boolean((status as JobStatus & { actions_incomplete_reason?: string }).actions_incomplete_reason));
  }, [status, current]);

  const loadOlder = async (): Promise<void> => {
    if (!client || !current || status?.actions_error || !next || loading) return;
    const cursor = next, token = generation.current, newest = first.current;
    setLoading(true); setPageError(''); setNotice('');
    try {
      const page = await client.jobsActions({ ...target, cursor, limit: 50 });
      if (token !== generation.current || currentFirst.current !== newest) return;
      if (page.next_cursor && (page.next_cursor === cursor || seenCursors.current.has(page.next_cursor))) throw new Error('The action history cursor did not advance.');
      seenCursors.current.add(cursor);
      if ((page as typeof page & { incomplete_reason?: string }).incomplete_reason) setIncomplete(true);
      setOlder((prior) => {
        const seen = new Set([...latest, ...prior].map(actionId));
        return [...prior, ...page.actions.filter((action) => { const id = actionId(action); if (seen.has(id)) return false; seen.add(id); return true; })];
      });
      setNext(page.next_cursor ?? '');
    } catch (cause) {
      if (token === generation.current && currentFirst.current === newest) setPageError(messageOf(cause));
    } finally {
      if (token === generation.current) setLoading(false);
    }
  };

  const rows = [...latest, ...older];
  const latestError = status?.actions_error ?? '';
  return <details className="jobs__execution" aria-busy={loading || undefined}>
    <summary>Control history</summary>
    {!current && observed && <p className="jobs__muted">Showing the last observed history. Refresh the selected job to confirm it.</p>}
    {current && status?.actions_error && observed && <p className="jobs__muted">Showing the previous history; the latest read failed.</p>}
    {notice && <p role="status">{notice}</p>}
    {incomplete && <p role="status">Earlier control history is incomplete. Saved readable actions remain available; the original damaged evidence is retained for recovery.</p>}
    {latestError && <p className="jobs__notice jobs__notice--error" role="alert">Action history could not be read: {latestError} <button type="button" className="jobs__load-more" onClick={refresh} disabled={!client}>Retry history</button></p>}
    {pageError && <p className="jobs__notice jobs__notice--error" role="alert">Older action history could not be read: {pageError}</p>}
    {!observed && !latestError && !pageError && <p className="jobs__muted">Action history has not been observed.</p>}
    {observed && rows.length === 0 && <p className="jobs__muted">No control actions have been observed.</p>}
    {rows.length > 0 && <ol aria-label="Command control actions, newest first">{rows.map((action) =>
      <li key={actionId(action)}><strong>{actionKind(action)}</strong>: {actionMessage(action)} <small>Command {action.receipt.command_id}</small></li>)}</ol>}
    {next && <button type="button" className="jobs__load-more" onClick={() => void loadOlder()} disabled={!current || !client || Boolean(latestError) || loading}>{loading ? 'Loading older actions…' : pageError ? 'Retry older actions' : 'Load older actions'}</button>}
    {observed && !next && rows.length > 0 && <p className="jobs__muted">{incomplete ? 'All readable control actions are shown.' : 'All observed control actions are shown.'}</p>}
  </details>;
}
