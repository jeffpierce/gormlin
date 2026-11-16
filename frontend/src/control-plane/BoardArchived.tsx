import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useId, useRef, useState } from 'react';
import { BoardOrphanSidecars } from './BoardOrphanSidecars';
import type { ArchivedJob } from '../bridge/generated/jobFiles.gen';
import type { useArchivedJobs } from './useArchivedJobs';
import type { OllamaSetupJob } from '../bridge/onboardingLocalClient';
import { BoardSetupReview } from './BoardSetupReview';
import { RowMenuName, useRowMenu } from '../primitives/menu';
import { bindRowMenu } from '../primitives/menu/rowMenuTypes';
import { archivedRowMenu } from './boardRowMenu';
import { copyFromRowMenu } from './rowMenuActions';

type Archived = ReturnType<typeof useArchivedJobs>;
const KIND_WORD: Readonly<Record<string, string>> = { command: 'Command job', dag: 'Job run', goal: 'Goal', child: 'Child agent', embedding_setup: 'Ollama setup' };

function ArchivedRow({ job, archived, onOpenConversation, setupJob, setupIsCurrent, setupBusy, setupError, onAcknowledgeSetup }: { job: ArchivedJob; archived: Archived; onOpenConversation: (id: string) => Promise<void>; setupJob?: OllamaSetupJob; setupIsCurrent: (job: OllamaSetupJob) => boolean; setupBusy: boolean; setupError?: string; onAcknowledgeSetup?: (job: OllamaSetupJob) => void }) {
  const [confirming, setConfirming] = useState(false);
  const confirmDescription = useId();
  const deleteButton = useRef<HTMLButtonElement>(null);
  const confirmButton = useRef<HTMLButtonElement>(null);
  const wasConfirming = useRef(false);
  useEffect(() => {
    if (confirming) confirmButton.current?.focus();
    else if (wasConfirming.current) deleteButton.current?.focus();
    wasConfirming.current = confirming;
  }, [confirming]);
  const [opening, setOpening] = useState(false);
  const [openError, setOpenError] = useState('');
  const busy = archived.busy.has(job.id);
  const setupStale = job.kind === 'embedding_setup' && (!setupJob || !setupIsCurrent(setupJob));
  const name = job.title || job.id;
  const openParent = async () => {
    setOpening(true); setOpenError('');
    try { await onOpenConversation(job.owner_conversation_id); }
    catch (error) { setOpenError(error instanceof Error ? error.message : 'Could not open the parent conversation.'); }
    finally { setOpening(false); }
  };
  const canAct = () => job.kind !== 'embedding_setup' || (setupJob !== undefined && setupIsCurrent(setupJob));
  const menu = useRowMenu({ surface: 'board', kind: `archived_${job.kind}`, state: job.state, id: job.id, label: `${KIND_WORD[job.kind] ?? 'Job'} actions for ${name}` },
    bindRowMenu(archivedRowMenu({ kind: job.kind, id: job.id, ownerConversationId: job.owner_conversation_id, busy, setupStale, confirming, opening }), {
      open_parent: () => { void openParent(); }, unarchive: () => { if (canAct()) void archived.unarchive(job.id); }, delete: () => setConfirming(true),
      copy_id: () => copyFromRowMenu(job.id, job.kind === 'dag' ? 'run ID' : 'job ID', 'board') }));
  return <li className="boardWork__archivedRow" aria-label={`${name}, ${KIND_WORD[job.kind] ?? job.kind}, ${job.state}`} {...menu.rowProps}>
    <div className="boardWork__line">
      <div className="boardWork__name"><RowMenuName menu={menu} label={`Actions for ${name}`}><strong>{name}</strong></RowMenuName><small>{KIND_WORD[job.kind] ?? job.kind}</small></div>
      <span className="boardWork__state">{job.state}{job.cause && <small>{job.cause}</small>}</span>
      <span className="boardWork__task">Last updated <time dateTime={job.updated_at}>{new Date(job.updated_at).toLocaleString()}</time></span>
      <div className="boardWork__actions">
        {confirming
          ? <><button ref={confirmButton} type="button" className="boardWork__danger" disabled={busy || setupStale} onClick={() => { setConfirming(false); if (job.kind !== 'embedding_setup' || (setupJob && setupIsCurrent(setupJob))) void archived.remove(job.id); }} aria-label={`Confirm delete ${name}`} aria-describedby={confirmDescription}>{job.kind === 'dag' ? 'Delete run' : 'Delete for good'}</button>
            <button type="button" onClick={() => setConfirming(false)}>Keep</button></>
          : <><button type="button" disabled={busy || setupStale} onClick={() => { if (job.kind !== 'embedding_setup' || (setupJob && setupIsCurrent(setupJob))) void archived.unarchive(job.id); }} aria-label={`Unarchive ${name}`}>{busy ? 'Working…' : 'Unarchive'}</button>
            <button ref={deleteButton} type="button" disabled={busy || setupStale} onClick={() => setConfirming(true)} aria-label={`Delete ${name}`}>Delete</button></>}
      </div>
    </div>
    {confirming && <p id={confirmDescription}>{job.kind === 'dag' ? <>Delete {name} and its log? A record of its actions will be kept to recognize retries. It may include the original task instructions.</> : <>Delete {name} and its log for good?</>}</p>}
    {job.delivery_review && <div><p role="status">{job.delivery_review}</p>{job.owner_conversation_id && <button type="button" disabled={opening} onClick={() => void openParent()} aria-label={`Open parent conversation for ${name}`}>{opening ? 'Opening…' : 'Open parent conversation'}</button>}</div>}
    {job.kind === 'embedding_setup' && (setupJob && onAcknowledgeSetup ? <BoardSetupReview job={setupJob} busy={setupBusy} stale={setupStale} error={setupError} onAcknowledge={onAcknowledgeSetup} /> : <p role="status">Setup details are unavailable. Refresh the Board or review setup history before deleting.</p>)}
    {openError && <p role="alert"><CodedMessage text={openError} /></p>}
    {archived.rowErrors[job.id] && <p className="boardSurface__error" role="alert">{archived.rowErrors[job.id]}</p>}
    {menu.element}
  </li>;
}

function ExactChildReview({ job, onOpenConversation }: { job: ArchivedJob; onOpenConversation: (id: string) => Promise<void> }) {
  const [opening, setOpening] = useState(false);
  const [error, setError] = useState('');
  const open = async () => {
    setOpening(true); setError('');
    try { await onOpenConversation(job.owner_conversation_id); }
    catch (cause) { setError(cause instanceof Error ? cause.message : 'Could not open the parent conversation.'); }
    finally { setOpening(false); }
  };
  return <div aria-label="Archived child review result">
    <p><strong>{job.title || job.id}</strong> · Child agent · {job.state} · ID: {job.id}</p>
    {job.cause && <p>{job.cause}</p>}
    <p role="status">{job.delivery_review || 'No delivery warning was found in the retained child evidence.'}</p>
    {job.delivery_review && job.owner_conversation_id && <button type="button" disabled={opening} onClick={() => void open()}>{opening ? 'Opening…' : 'Open parent conversation'}</button>}
    {error && <p role="alert"><CodedMessage text={error} /></p>}
  </div>;
}

/** Archived jobs, read when opened. Unarchive returns a job to Recent jobs. */
export function BoardArchived({ archived, onOpenConversation, setupJobs = [], setupIsCurrent, setupBusy, setupErrors, onAcknowledgeSetup }: { archived: Archived; onOpenConversation: (id: string) => Promise<void>; setupJobs?: readonly OllamaSetupJob[]; setupIsCurrent: (job: OllamaSetupJob) => boolean; setupBusy?: ReadonlySet<string>; setupErrors?: Readonly<Record<string, string>>; onAcknowledgeSetup?: (job: OllamaSetupJob) => void }) {
  const jobs = archived.page?.jobs ?? [];
  const [reviewID, setReviewID] = useState('');
  return <section className="boardWork" aria-labelledby="board-archived-heading">
    <h3 id="board-archived-heading">Archived jobs {archived.page?.total_exact && <span className="boardWork__count">{archived.page.total}</span>}</h3>
    <button type="button" onClick={archived.toggle} aria-expanded={archived.open}>{archived.open ? 'Hide archived jobs' : 'Show archived jobs'}</button>
    {archived.open && <>
      <form onSubmit={(event) => { event.preventDefault(); void archived.reviewChild(reviewID.trim()); }}>
        <label htmlFor="archived-child-review-id">Review an archived child by job ID</label>
        <input id="archived-child-review-id" value={reviewID} maxLength={128} pattern="[A-Za-z0-9._-]+" onChange={(event) => setReviewID(event.target.value)} />
        <button type="submit" disabled={!reviewID.trim() || archived.reviewLoading}>{archived.reviewLoading ? 'Checking…' : 'Review child delivery'}</button>
      </form>
      {archived.reviewError && <p role="alert"><CodedMessage text={archived.reviewError} /></p>}
      {archived.review && <ExactChildReview key={archived.review.id} job={archived.review} onOpenConversation={onOpenConversation} />}
      {archived.loading && !archived.page && <p className="boardSurface__empty">Reading the archive…</p>}
      {archived.loading && archived.page && <p role="status">Refreshing archived jobs…</p>}
      {archived.error && <p className="boardSurface__error" role="alert"><CodedMessage text={archived.error} /> <button type="button" disabled={archived.loading} onClick={() => void archived.load()}>Refresh archive</button></p>}
      {Object.entries(archived.rowErrors).filter(([id]) => !jobs.some((job) => job.id === id) && !(archived.page?.orphan_sidecars ?? []).some((row) => row.id === id)).map(([id, message]) =>
        <p className="boardSurface__error" role="alert" key={id}>{id}: {message} <button type="button" disabled={archived.busy.has(id)} onClick={() => archived.retry(id)}>Retry</button></p>)}
      {archived.page && !archived.page.total_exact && <p role="status">Some archived records could not be attributed or ordered. The total is unavailable; only verified, orderable jobs are shown.</p>}
      {archived.page && jobs.length === 0 && archived.page.total_exact && <p className="boardSurface__empty">Nothing is archived.</p>}
      {archived.page && jobs.length === 0 && !archived.page.total_exact && <p className="boardSurface__empty">No verified archived jobs were found.</p>}
      {jobs.length > 0 && <ul>{jobs.map((job) => <ArchivedRow key={job.id} job={job} archived={archived} onOpenConversation={onOpenConversation} setupJob={setupJobs.find((item) => item.job_id === job.id && item.archived)} setupIsCurrent={setupIsCurrent} setupBusy={setupBusy?.has(`setup:${job.id}`) ?? false} setupError={setupErrors?.[`setup:${job.id}`]} onAcknowledgeSetup={onAcknowledgeSetup} />)}</ul>}
      <BoardOrphanSidecars archived={archived} />
      {archived.page?.total_exact && archived.page.total > jobs.length && <p className="boardWork__reason">Showing {jobs.length} of {archived.page.total} verified archived jobs.</p>}
      {archived.page?.has_more && <button type="button" disabled={archived.loading || archived.loadingMore} onClick={() => void archived.loadMore()}>{archived.loadingMore ? 'Loading…' : 'Load more archived jobs'}</button>}
    </>}
  </section>;
}
