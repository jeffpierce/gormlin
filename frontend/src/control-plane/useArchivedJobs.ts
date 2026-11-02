import { useCallback, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ArchivedJobList } from '../bridge/generated/jobFiles.gen';

const messageOf = (cause: unknown, fallback: string): string =>
  typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' && cause.message ? cause.message : fallback;

/** The Archived view. It reads the archive when opened and after its own actions, never on a timer. */
export function useArchivedJobs(client: HostClient, onRestored: () => void) {
  const [open, setOpen] = useState(false);
  const [page, setPage] = useState<ArchivedJobList | undefined>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState<ReadonlySet<string>>(new Set());
  const [rowErrors, setRowErrors] = useState<Readonly<Record<string, string>>>({});

  const load = useCallback(async () => {
    setLoading(true);
    try { setPage(await client.jobsArchived()); setError(''); }
    catch (cause) { setError(`The archive could not be read: ${messageOf(cause, 'the host gave no reason')}`); }
    finally { setLoading(false); }
  }, [client]);

  const toggle = useCallback(() => {
    if (open) { setOpen(false); return; }
    setOpen(true); void load();
  }, [open, load]);

  /** Called after a Recent-row action moved a job into (or out of) the archive. */
  const changed = useCallback(() => { if (open) void load(); }, [open, load]);

  const act = useCallback(async (id: string, verb: 'Unarchive' | 'Delete') => {
    setBusy((current) => new Set(current).add(id));
    setRowErrors((current) => { const next = { ...current }; delete next[id]; return next; });
    try {
      if (verb === 'Unarchive') await client.jobsUnarchive(id); else await client.jobsDelete(id);
      await load(); onRestored();
    } catch (cause) {
      setRowErrors((current) => ({ ...current, [id]: `${verb} failed: ${messageOf(cause, 'the host gave no reason')}` }));
    } finally {
      setBusy((current) => { const next = new Set(current); next.delete(id); return next; });
    }
  }, [client, load, onRestored]);

  return { open, page, loading, error, busy, rowErrors, toggle, changed,
    unarchive: (id: string) => act(id, 'Unarchive'), remove: (id: string) => act(id, 'Delete') };
}
