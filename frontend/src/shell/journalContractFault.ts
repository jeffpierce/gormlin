import { typedErrorOf } from './transcriptModel';

// Recognized wire faults retain bounded detail for diagnostics.
export function journalContractFault(error: unknown): string | null {
  if (typedErrorOf(error) || !(error instanceof Error)) return null;
  const message = error.message.replace(/\s+/g, ' ').trim();
  return /^(?:The host returned (?:an incomplete|(?:a )?malformed) [a-z0-9 .-]+|Saved frame replay returned an invalid scan cursor)\.$/i.test(message)
    ? message.slice(0, 240) : null;
}
