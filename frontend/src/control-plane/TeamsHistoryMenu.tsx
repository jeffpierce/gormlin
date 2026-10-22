export function TeamsHistoryMenu({ hasHistory, hasOlder, hasNewer, canMarkRead, marking, recovering,
  onHistory, onMarkRead, onRecover }: {
  readonly hasHistory: boolean;
  readonly hasOlder: boolean;
  readonly hasNewer: boolean;
  readonly canMarkRead: boolean;
  readonly marking: boolean;
  readonly recovering: boolean;
  readonly onHistory?: (action: 'older' | 'newer' | 'latest') => void;
  readonly onMarkRead: () => void;
  readonly onRecover: () => void;
}) {
  return <details className="teamsSurface__historyMenu">
    <summary>History</summary>
    <div className="teamsSurface__historyToolbar" aria-label="Teams retained history">
      <button type="button" disabled={!hasHistory || !onHistory || !hasOlder} onClick={() => onHistory?.('older')}>Older</button>
      <button type="button" disabled={!hasHistory || !onHistory || !hasNewer} onClick={() => onHistory?.('newer')}>Newer</button>
      <button type="button" disabled={!hasHistory || !onHistory || (!hasOlder && !hasNewer)} onClick={() => onHistory?.('latest')}>Latest</button>
      <button type="button" disabled={!canMarkRead || marking} onClick={onMarkRead}>{marking ? 'Marking…' : 'Mark read'}</button>
      <button type="button" disabled={recovering} onClick={onRecover}>{recovering ? 'Recovering…' : 'Recover pending deliveries'}</button>
    </div>
  </details>;
}
