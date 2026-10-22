import type { ShellMessage } from './transcriptModel';

/** Finds fresh typed Gemini retirement refusals without inspecting their text. */
export function retiredModelFailureOperations(messages: readonly ShellMessage[]): string[] {
  const operations = new Set<string>();
  for (const row of messages) {
    if (row.notice) continue;
    for (const segment of row.segments) {
      if (segment.kind !== 'tool-call') continue;
      const call = segment.toolCall;
      const historical = call.kind === 'typed-error' || call.kind === 'outcome' ? call.historical : false;
      const error = call.kind === 'typed-error' ? call
        : call.kind === 'outcome' ? call.error : undefined;
      if (!error || historical || error.causeType !== 'model_retired'
        || error.cause?.providerStatus !== '404') continue;
      const operationId = row.chronology?.operationId ?? error.references?.operationId;
      if (operationId) operations.add(operationId);
    }
  }
  return [...operations];
}
