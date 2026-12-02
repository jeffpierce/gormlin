import { isObject, stringValue } from '../bridge/clientTypes';
import type { PalaceCitationsPosting, PalaceCitationsReply } from '../bridge/generated/palace.gen';

export type CitationAction = 'backlinks' | 'drift' | 'dangling';
type CitationPage = { readonly key: string; readonly reply: PalaceCitationsReply; readonly total: number; readonly count: number; readonly offset: number };
type CitationReadError = { readonly message: string; readonly code?: string; readonly detail?: string; readonly restart: boolean };
export type CitationResultState = { readonly page: CitationPage | null; readonly error: CitationReadError | null; readonly loading: boolean };

export function citationReadError(cause: unknown): CitationReadError {
  const failure = isObject(cause) ? cause : {};
  const code = stringValue(failure.code);
  const detail = stringValue(failure.cause_detail);
  return {
    message: stringValue(failure.message) ?? 'The citation query could not be completed.', code, detail,
    restart: code === 'ERR-GENERATION-STALE' || detail === 'citation_cursor_invalid',
  };
}

const sameScope = (a: readonly string[], b: readonly string[]): boolean =>
  a.length === b.length && [...a].sort().every((name, index) => name === b[index]);
const validCount = (count: number): boolean => Number.isSafeInteger(count) && count >= 0;
const malformed = () => new Error('The host returned an unqualified citation result. Try refreshing.');

export function citationPage(reply: PalaceCitationsReply, action: CitationAction, databases: readonly string[],
  key: string, offset: number, expectedTotal?: number): CitationPage {
  if (reply.action !== action || !Array.isArray(reply.scope) || !sameScope(reply.scope, databases) || !reply.freshness ||
      !Array.isArray(reply.generations) || !sameScope(reply.generations.map((value) => value.database), databases) ||
      (reply.next_cursor !== undefined && typeof reply.next_cursor !== 'string')) throw malformed();
  let count: number;
  let total: number;
  if (action === 'drift') {
    const drift = reply.drift;
    if (!Array.isArray(drift) || drift.some((item) => !Array.isArray(item.missing) || !Array.isArray(item.extra))) throw malformed();
    count = drift.reduce((sum, item) => sum + item.missing.length + item.extra.length, 0);
    // The cross-database bucket breaks out rows that are already counted in
    // the totals grouped by source database. It must not be added again.
    total = reply.visible_total ?? drift.reduce((sum, item) => item.database
      ? sum + (item.missing_total ?? item.missing.length) + (item.extra_total ?? item.extra.length) : sum, 0);
  } else {
    const postings = reply[action];
    if (postings !== undefined && !Array.isArray(postings)) throw malformed();
    count = postings?.length ?? 0;
    total = reply.visible_total ?? 0; // A zero count can be omitted on the wire.
  }
  if (!validCount(total) || (expectedTotal !== undefined && total !== expectedTotal) ||
      (reply.next_cursor ? count === 0 || offset + count >= total : offset + count !== total) ||
      (action === 'dangling' && reply.out_of_scope !== undefined && !validCount(reply.out_of_scope))) throw malformed();
  return { key, reply, count, total, offset };
}

const titles = { backlinks: 'Backlinks', drift: 'Drift summary', dangling: 'Dangling citations' } as const;
const labels = { backlinks: 'backlinks', drift: 'citation drift', dangling: 'dangling citations' } as const;
const rowNames = { backlinks: 'backlinks', drift: 'drift postings', dangling: 'dangling citations' } as const;

function PostingList({ postings, prefix }: { postings: readonly PalaceCitationsPosting[]; prefix?: string }) {
  return <ul>{postings.map((posting, index) => <li key={index}>
    <span>{prefix ? `${prefix}: ` : ''}{posting.source.database} #{posting.source.id} cites {posting.target.database} #{posting.target.id}.</span>
    {posting.resolution === 'out_of_scope' && <span>Target is outside the read scope; its existence was not checked.</span>}
    {posting.resolution === 'dangling' && <span>Target was not found in the read scope.</span>}
  </li>)}</ul>;
}

export function CitationResult({ action, result, stale, disabled, onPage }: {
  action: CitationAction; result: CitationResultState; stale: boolean; disabled: boolean;
  onPage: (cursor?: string, offset?: number, total?: number) => void;
}) {
  const { page, error, loading } = result;
  const earlier = stale || !!error;
  const blocked = disabled || loading;
  const next = page?.reply.next_cursor;
  return <section aria-label={`Citation ${action}`}>
    <h3>{titles[action]}</h3>
    {action === 'drift' && <p>Drift covers the scoped citation index. This report does not apply changes.</p>}
    {error && <p role="alert">Could not read {labels[action]}. {error.code && <code>{error.code}{error.detail ? ` / ${error.detail}` : ''}</code>} {error.message}{page ? ' Showing the earlier page below.' : ''}</p>}
    <p role="status">{loading ? `Reading ${labels[action]}.` : page ? <>
      {earlier && 'Earlier result. '}
      Showing {page.count ? `${(page.offset + 1).toLocaleString()}-${(page.offset + page.count).toLocaleString()}` : '0'} of {page.total.toLocaleString()} {rowNames[action]}.
    </> : null}</p>
    {(page || error) && <div className="memoryRelationships__controls">
      {(next || (page && page.offset > 0)) && <button type="button" aria-label={`Load next ${labels[action]} page`}
        aria-disabled={blocked || stale || !next || !!error?.restart}
        onClick={() => { if (!blocked && !stale && next && page && !error?.restart) onPage(next, page.offset + page.count, page.total); }}>Load next page</button>}
      <button type="button" aria-label={`Start over: ${labels[action]}`}
        aria-disabled={blocked} onClick={() => { if (!blocked) onPage(); }}>Start over</button>
    </div>}
    {page && <>
      <p>Scope: {page.reply.scope.join(', ')}.</p>
      <p>Observed: {page.reply.freshness}; {page.reply.generations.map((value) =>
        `${value.database} sequence ${value.sequence}, digest ${value.digest}`).join('; ')}
        {page.reply.crosslink_revision !== undefined ? `; crosslink revision ${page.reply.crosslink_revision} observed separately` : ''}.</p>
      {action === 'drift' ? <ul>{page.reply.drift?.map((item) => <li key={item.database}>
        <strong>{item.database || 'Cross-database (included in database totals)'}</strong>
        {item.stored_unavailable ? <span>Stored cross-database links are unavailable; drift cannot be assessed.</span> :
          <span>{item.missing_total ?? item.missing.length} missing and {item.extra_total ?? item.extra.length} extra citation postings.</span>}
        <span>Quarantine: {item.quarantined === 'not-observed' ? 'not observed' : item.quarantined}.</span>
        {item.missing.length > 0 && <PostingList postings={item.missing} prefix="Missing" />}
        {item.extra.length > 0 && <PostingList postings={item.extra} prefix="Extra" />}
      </li>)}</ul> : <>
        {action === 'dangling' && <p>{page.reply.out_of_scope === undefined
          ? 'The host did not report how many targets were outside the read scope.'
          : `${page.reply.out_of_scope.toLocaleString()} citations point to databases outside the read scope and were not checked.`}</p>}
        {page.total === 0 ? <p>No {labels[action]} were found in this scope.</p> : <PostingList postings={page.reply[action] ?? []} />}
      </>}
    </>}
  </section>;
}
