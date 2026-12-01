export interface TypedFailureCause {
  readonly source?: string;
  readonly type?: string;
  readonly message?: string;
  /** Provider HTTP status as the host recorded it (evidence, never resend authority). */
  readonly providerStatus?: string;
  /** Bounded provider Retry-After, in milliseconds, when the provider sent one. */
  readonly retryAfterMs?: number;
}

export interface TypedFailureReferences {
  readonly operationId?: string;
  readonly receiptId?: string;
  readonly attemptIds?: readonly string[];
}

function object(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function boundedText(value: unknown, max: number): string | undefined {
  return typeof value === 'string' && value !== '' ? value.slice(0, max) : undefined;
}

/** Read only the host's bounded typed cause and correlation identifiers. */
export function typedFailureDetails(envelope: Record<string, unknown>, error: Record<string, unknown>): {
  causeType?: string; causeDetail?: string; cause?: TypedFailureCause; references?: TypedFailureReferences;
} {
  const underlying = object(error.underlying_cause) ? error.underlying_cause : null;
  const code = typeof error.code === 'string' ? error.code : '';
  const oldToolLimit = code === 'ERR-ROUTE-UNAVAILABLE' && underlying?.source === 'seam.ProviderAdapter'
    && underlying.type === 'dispatch_error' && typeof underlying.message === 'string'
    && underlying.message.startsWith('ERR-TOOL-ITERATIONS: tool loop exceeded');
  const causeType = oldToolLimit ? 'tool_iterations_exceeded'
    : underlying && typeof underlying.type === 'string' && underlying.type.length <= 128 ? underlying.type : undefined;
  const causeDetail = boundedText(error.cause_detail, 128);
  const cause = underlying === null ? undefined : {
    ...(boundedText(underlying.source, 128) ? { source: boundedText(underlying.source, 128) } : {}),
    ...(boundedText(underlying.type, 128) ? { type: boundedText(underlying.type, 128) } : {}),
    ...(boundedText(underlying.message, 1024) ? { message: boundedText(underlying.message, 1024) } : {}),
    ...(boundedText(underlying.provider_status, 16) ? { providerStatus: boundedText(underlying.provider_status, 16) } : {}),
    ...(typeof underlying.retry_after_ms === 'number' && Number.isSafeInteger(underlying.retry_after_ms) && underlying.retry_after_ms >= 0
      ? { retryAfterMs: underlying.retry_after_ms } : {}),
  };
  const operationId = boundedText(envelope.operation_id, 128);
  const receiptId = boundedText(envelope.receipt_id, 128);
  const attemptId = boundedText(envelope.attempt_id, 128);
  const attemptIds = Array.isArray(envelope.usage_attempt_ids)
    ? envelope.usage_attempt_ids.filter((id): id is string => typeof id === 'string' && id !== '').slice(0, 16).map((id) => id.slice(0, 128))
    : attemptId ? [attemptId] : undefined;
  const references = operationId || receiptId || attemptIds?.length
    ? { ...(operationId ? { operationId } : {}), ...(receiptId ? { receiptId } : {}), ...(attemptIds?.length ? { attemptIds } : {}) }
    : undefined;
  return { ...(causeType ? { causeType } : {}), ...(causeDetail ? { causeDetail } : {}), ...(cause ? { cause } : {}), ...(references ? { references } : {}) };
}
