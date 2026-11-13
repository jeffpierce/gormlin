import { useCallback, useEffect, useId, useMemo, useRef, useState, type FormEvent, type KeyboardEvent } from 'react';
import { HELP_HOME, HELP_PAGES, helpPage } from './helpPages';
import { HelpMarkdown } from './HelpMarkdown';
import { searchHelp } from './helpSearch';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';
import '../primitives/target-size/target-size.css';
import './help.css';

interface Location { readonly page: string; readonly anchor: string | null }

// The reading position survives a trip to another stage tab within one session.
let lastLocation: Location = { page: HELP_HOME, anchor: null };

export interface HelpViewProps {
  /** Opens an absolute web link in a Browser tab. */
  readonly onOpenLink?: (url: string) => void;
}

/** The in-app manual: the pages of docs/manual, a contents list, search, and links between pages. */
export function HelpView({ onOpenLink }: HelpViewProps) {
  const [location, setLocation] = useState<Location>(lastLocation);
  const [trail, setTrail] = useState<readonly Location[]>([]);
  const [query, setQuery] = useState('');
  const [announcement, setAnnouncement] = useState('');
  const articleRef = useRef<HTMLElement | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const searchId = useId();
  const page = helpPage(location.page) ?? HELP_PAGES[0];
  const hits = useMemo(() => searchHelp(query), [query]);
  const searching = query.trim() !== '';

  const go = useCallback((id: string, anchor: string | null) => {
    setTrail((previous) => [...previous.slice(-49), lastLocation]);
    lastLocation = { page: id, anchor };
    setLocation(lastLocation);
  }, []);
  const back = useCallback(() => {
    const target = trail[trail.length - 1];
    if (target === undefined) return;
    lastLocation = target;
    setLocation(target);
    setTrail(trail.slice(0, -1));
  }, [trail]);

  // After every navigation: bring the target into view and move keyboard focus there.
  useEffect(() => {
    const article = articleRef.current;
    if (article === null || page === undefined) return;
    const target = location.anchor === null ? null : document.getElementById(location.anchor);
    if (target !== null && article.contains(target)) {
      target.scrollIntoView({ block: 'start' });
      target.focus({ preventScroll: true });
      setAnnouncement(`${target.textContent ?? ''}, in ${page.title}`);
    } else {
      article.scrollTop = 0;
      article.querySelector<HTMLElement>('h1')?.focus({ preventScroll: true });
      setAnnouncement(`${page.title}, page opened`);
    }
  }, [location, page]);

  useEffect(() => {
    const onKey = (event: globalThis.KeyboardEvent): void => {
      const inField = event.target instanceof HTMLElement && event.target.closest('input, textarea, select, [contenteditable="true"]') !== null;
      if (event.key === '/' && !inField && !event.ctrlKey && !event.metaKey && !event.altKey) {
        event.preventDefault();
        searchRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  if (page === undefined) return <p className="stage__empty-copy">The manual is not bundled in this build.</p>;

  const onSearchKey = (event: KeyboardEvent<HTMLInputElement>): void => {
    if (inputMethodOwnsKey(event, 'help_search', 'shell')) return; // Esc that cancels a composition keeps the query
    if (event.key === 'Escape' && query !== '') { event.preventDefault(); event.stopPropagation(); setQuery(''); }
  };
  const submit = (event: FormEvent): void => {
    event.preventDefault();
    const first = hits[0];
    if (first !== undefined) go(first.page.id, first.slug);
  };
  const quoted = query.trim();

  return (
    <div className="help" role="region" aria-label="Help">
      <p className="help__sr" role="status" aria-live="polite">{announcement}</p>
      <div className="help__side">
        <form className="help__search" role="search" onSubmit={submit}>
          <label htmlFor={searchId}>Search the manual</label>
          <input id={searchId} ref={searchRef} type="search" value={query} placeholder="Press / to search" autoComplete="off"
            onChange={(event) => setQuery(event.target.value)} onKeyDown={onSearchKey} className="target-size" />
        </form>
        <nav aria-label="Manual contents" className="help__nav">
          {searching ? (
            <>
              <p className="help__count" role="status">{hits.length === 0 ? `No matches for "${quoted}".` : `${hits.length} ${hits.length === 1 ? 'match' : 'matches'} for "${quoted}".`}</p>
              <ol className="help__hits">
                {hits.map((hit, index) => (
                  <li key={`${index}:${hit.page.id}#${hit.slug ?? ''}`}>
                    <a href={`#${hit.page.id}`} onClick={(event) => { event.preventDefault(); go(hit.page.id, hit.slug); }}>
                      <span className="help__hit-title">{hit.heading}</span>
                      <span className="help__hit-page">{hit.page.title}</span>
                      <span className="help__hit-snippet">{hit.snippet}</span>
                    </a>
                  </li>
                ))}
              </ol>
              <button type="button" className="help__clear target-size" onClick={() => { setQuery(''); searchRef.current?.focus(); }}>Clear search</button>
            </>
          ) : (
            <ul className="help__toc">
              {HELP_PAGES.map((entry) => {
                const current = entry.id === page.id;
                return (
                  <li key={entry.id} className={entry.id.startsWith('admin-') ? 'help__toc-sub' : undefined}>
                    <a href={`#${entry.id}`} aria-current={current ? 'page' : undefined} onClick={(event) => { event.preventDefault(); go(entry.id, null); }}>{entry.title}</a>
                    {current ? (
                      <ul className="help__toc-sections" aria-label={`Sections of ${entry.title}`}>
                        {entry.headings.filter((heading) => heading.level === 2).map((heading) => (
                          <li key={heading.slug}><a href={`#${heading.slug}`} onClick={(event) => { event.preventDefault(); go(entry.id, heading.slug); }}>{heading.text}</a></li>
                        ))}
                      </ul>
                    ) : null}
                  </li>
                );
              })}
            </ul>
          )}
        </nav>
      </div>
      <article ref={articleRef} className="help__page" aria-label={page.title} tabIndex={-1}>
        <div className="help__bar">
          {trail.length > 0 ? <button type="button" className="help__back target-size" onClick={back}>Back</button> : null}
          {page.id !== HELP_HOME ? <button type="button" className="help__back target-size" onClick={() => go(HELP_HOME, null)}>Contents</button> : null}
        </div>
        <HelpMarkdown page={page} onNavigate={go} onOpenLink={onOpenLink} />
      </article>
    </div>
  );
}

export default HelpView;
