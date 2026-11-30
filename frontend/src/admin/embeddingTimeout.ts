import { PALACE_EMBEDDING_MAX_TIMEOUT_SECONDS } from '../bridge/palaceConstants';

/**
 * The embedding timeout's range and its one meaning. The ceiling is the largest
 * span a time.Duration can hold (seam.MaxPalaceEmbeddingTimeoutSeconds): it
 * bounds what Gormlin can represent, not how long the operator may wait. The
 * selected timeout stays the request's only deadline, and Stop still ends the
 * work sooner.
 */
export const EMBEDDING_TIMEOUT_DETAIL = `The only time limit on the next embedding or semantic search, connection setup included. A whole number of seconds from 1 to ${PALACE_EMBEDDING_MAX_TIMEOUT_SECONDS.toLocaleString('en-US')} inclusive; that ceiling is the largest span a 64-bit duration can hold, not a cap Gormlin chose. Stop or cancel still ends the work sooner.`;

/** The refusal sentence for a timeout the host cannot represent, or null when it fits. */
export function embeddingTimeoutProblem(value: string): string | null {
  const seconds = Number(value);
  if (value.trim() === '' || !Number.isInteger(seconds) || seconds < 1 || seconds > PALACE_EMBEDDING_MAX_TIMEOUT_SECONDS) {
    return `Embedding timeout must be a whole number of seconds from 1 to ${PALACE_EMBEDDING_MAX_TIMEOUT_SECONDS.toLocaleString('en-US')}; the upper bound is what Gormlin can represent.`;
  }
  return null;
}
