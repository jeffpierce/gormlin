export interface RecentMore {
  /** Rows the Board has read but not shown yet, or older jobs left on the host. */
  readonly more: boolean;
  readonly reading: boolean;
  readonly error: string;
  readonly showMore: () => Promise<void>;
}

/** The foot of Recent jobs: Show more adds the next rows below the ones on screen, so the scroll position stays where it is. */
export function BoardRecentMore({ recent }: { recent: RecentMore }) {
  return <div className="boardWork__more">
    {recent.more
      // Not disabled while reading: a disabled button drops keyboard focus. A second press while reading does nothing.
      ? <button type="button" aria-busy={recent.reading} onClick={() => void recent.showMore()}>{recent.reading ? 'Loading…' : 'Show more'}</button>
      : <p className="boardWork__note">No older runs</p>}
    {recent.error && <p className="boardSurface__error" role="alert">{recent.error}</p>}
  </div>;
}
