import { CodedMessage } from '../shell/CodedMessage';
import { useState } from 'react';
import type { ArchivedJob } from '../bridge/generated/jobFiles.gen';
import type { useArchivedJobs } from './useArchivedJobs';

type Archived = ReturnType<typeof useArchivedJobs>;
const KIND_WORD: Readonly<Record<string, string>> = { command: 'Command job', dag: 'Job run', goal: 'Goal', child: 'Child agent' };

function ArchivedRow({ job, archived }: { job: ArchivedJob; archived: Archived }) {
  const [confirming, setConfirming] = useState(false);
  const busy = archived.busy.has(job.id);
  const name = job.title || job.id;
  return <li className="boardWork__archivedRow" aria-label={`${name}, ${KIND_WORD[job.kind] ?? job.kind}, ${job.state}`}>
    <div className="boardWork__line">
      <div className="boardWork__name"><strong>{name}</strong><small>{KIND_WORD[job.kind] ?? job.kind}</small></div>
      <span className="boardWork__state">{job.state}{job.cause && <small>{job.cause}</small>}</span>
      <span className="boardWork__task">Finished <time dateTime={job.updated_at}>{new Date(job.updated_at).toLocaleString()}</time></span>
      <div className="boardWork__actions">
        {confirming
          ? <><button type="button" className="boardWork__danger" disabled={busy} onClick={() => { setConfirming(false); void archived.remove(job.id); }} aria-label={`Confirm delete ${name}`}>Delete for good</button>
            <button type="button" onClick={() => setConfirming(false)}>Keep</button></>
          : <><button type="button" disabled={busy} onClick={() => void archived.unarchive(job.id)} aria-label={`Unarchive ${name}`}>{busy ? 'Working…' : 'Unarchive'}</button>
            <button type="button" disabled={busy} onClick={() => setConfirming(true)} aria-label={`Delete ${name}`}>Delete</button></>}
      </div>
    </div>
    {archived.rowErrors[job.id] && <p className="boardSurface__error" role="alert">{archived.rowErrors[job.id]}</p>}
  </li>;
}

/** Archived jobs, read when opened. Unarchive returns a job to Recent jobs; Delete removes it and its log for good. */
export function BoardArchived({ archived }: { archived: Archived }) {
  const jobs = archived.page?.jobs ?? [];
  return <section className="boardWork" aria-labelledby="board-archived-heading">
    <h3 id="board-archived-heading">Archived jobs {archived.page && <span className="boardWork__count">{archived.page.total}</span>}</h3>
    <button type="button" onClick={archived.toggle} aria-expanded={archived.open}>{archived.open ? 'Hide archived jobs' : 'Show archived jobs'}</button>
    {archived.open && <>
      {archived.loading && !archived.page && <p className="boardSurface__empty">Reading the archive…</p>}
      {archived.error && <p className="boardSurface__error" role="alert"><CodedMessage text={archived.error} /></p>}
      {archived.page && jobs.length === 0 && <p className="boardSurface__empty">Nothing is archived.</p>}
      {jobs.length > 0 && <ul>{jobs.map((job) => <ArchivedRow key={job.id} job={job} archived={archived} />)}</ul>}
      {archived.page && archived.page.total > jobs.length && <p className="boardWork__reason">Showing the newest {jobs.length} of {archived.page.total} archived jobs.</p>}
    </>}
  </section>;
}
