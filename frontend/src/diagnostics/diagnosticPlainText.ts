import type { HostDiagnosticEntry } from '../bridge/generated/hostDiagnostics.gen';

/** Causes the host reports as bare codes, in the words an operator would use. Unknown codes fall back to their own words. */
const causeWords: Readonly<Record<string, string>> = {
  records_stop_without_shutdown: 'The last record from that session is not a clean shutdown, so Gormlin was closed or stopped abruptly.',
};

const sentence = (text: string): string => text === '' ? text : text.charAt(0).toUpperCase() + text.slice(1);
const isCode = (text: string): boolean => /^[a-z0-9]+([._-][a-z0-9]+)+$/i.test(text) && !/\s/.test(text);
const codeWords = (text: string): string => sentence(text.replace(/[._-]+/g, ' ').trim());

/** The leading "ERR-NAME:" code of a cause, split from the sentence that follows it. */
export function splitErrorCode(text: string): { readonly code: string; readonly words: string } {
  const match = /^(ERR-[A-Z0-9-]+):\s*([\s\S]*)$/.exec(text);
  return match ? { code: match[1]!, words: match[2]! } : { code: '', words: text };
}

export interface PlainDiagnostic {
  readonly message: string;
  readonly detail: string;
  /** Raw codes and original text, for the technical details disclosure. */
  readonly technical: readonly (readonly [string, string])[];
}

export function plainDiagnostic(entry: HostDiagnosticEntry): PlainDiagnostic {
  const technical: (readonly [string, string])[] = [];
  let message = entry.message;
  if (isCode(message)) { technical.push(['Message code', message]); message = codeWords(message); }
  const cause = entry.cause ?? '';
  let detail = '';
  if (cause !== '') {
    const { code, words } = splitErrorCode(cause);
    if (code !== '') technical.push(['Error code', code]);
    if (isCode(words) && causeWords[words] === undefined) { technical.push(['Cause code', words]); detail = codeWords(words); }
    else if (causeWords[words] !== undefined) { technical.push(['Cause code', words]); detail = causeWords[words]!; }
    else detail = words.replace(/ERR-[A-Z0-9-]+:\s*/g, (m) => { technical.push(['Error code', m.replace(/:\s*$/, '')]); return ''; });
  }
  if (entry.error_type) technical.push(['Error type', entry.error_type]);
  return { message: sentence(message), detail, technical };
}
