// Palace limits and deadlines the page applies. The bounds are the numbers the
// host enforces (internal/seam/palace_recall.go, palace_memory.go,
// palace_embedding_timeout.go) and refuses on, so the page never has to be the
// only place they exist.

/** Mirrors seam.PalaceMemoryMaxContentBytes, shared with Browser answer imports. */
export const PALACE_MEMORY_MAX_CONTENT_BYTES = 8 * 1024 * 1024;
/** Mirrors seam.PalaceRecallMaxQueryBytes. */
export const PALACE_RECALL_MAX_QUERY_BYTES = 4096;
/**
 * Mirrors seam.MaxPalaceEmbeddingTimeoutSeconds: the largest whole-second
 * timeout a time.Duration can hold. A representation limit, not a chosen cap.
 */
export const PALACE_EMBEDDING_MAX_TIMEOUT_SECONDS = 9_223_372_036;

export const PALACE_INDEX_PAGE_SIZE = 20;
export const PALACE_REQUEST_DEADLINE_MS = 30_000;
export const PALACE_LONG_DEADLINE_MS = 610_000;
