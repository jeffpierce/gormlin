export function mergeRows<T>(first: readonly T[], second: readonly T[], key: (item: T) => string): T[] {
  const rows = new Map<string, T>();
  for (const item of [...first, ...second]) if (!rows.has(key(item))) rows.set(key(item), item);
  return [...rows.values()];
}

interface CursorPageRequest<T> {
  readonly cursor: string;
  readonly namespace: 'goal' | 'prior';
  readonly generation: number;
  readonly currentGeneration: () => number;
  readonly consumed: Set<string>;
  readonly inFlight: Set<string>;
  readonly setLoading: (value: boolean) => void;
  readonly setError: (value: string) => void;
  readonly formatFailure: (cause: unknown, fallback: string) => string;
  readonly repeatedMessage: string;
  readonly failureMessage: string;
  readonly read: (cursor: string) => Promise<T>;
  readonly onPage: (page: T) => void;
}

export async function loadCursorPage<T>(request: CursorPageRequest<T>): Promise<void> {
  if (!request.cursor) return;
  const key = `${request.namespace}:${request.cursor}`;
  const reservation = `${request.generation}:${key}`;
  if (request.consumed.has(key)) { request.setError(request.repeatedMessage); return; }
  if ([...request.inFlight].some((item) => item.startsWith(`${request.generation}:`))) return;
  request.inFlight.add(reservation); request.setLoading(true);
  try {
    const page = await request.read(request.cursor);
    if (request.currentGeneration() !== request.generation) return;
    request.onPage(page);
    request.consumed.add(key);
  } catch (cause) {
    if (request.currentGeneration() === request.generation) {
      request.setError(request.formatFailure(cause, request.failureMessage));
    }
  } finally {
    request.inFlight.delete(reservation);
    if (request.currentGeneration() === request.generation) request.setLoading(false);
  }
}
