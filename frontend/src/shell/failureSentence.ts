/** A host refusal can arrive as "ERR-CODE: sentence". The picker shows the sentence; the code stays in the element's title. */
const CODE_PREFIX = /^(ERR-[A-Z0-9-]+):\s+/;

export function failureSentence(raw: string): string {
  return raw.replace(CODE_PREFIX, '');
}

export function failureCode(raw: string): string | undefined {
  return CODE_PREFIX.exec(raw)?.[1];
}
