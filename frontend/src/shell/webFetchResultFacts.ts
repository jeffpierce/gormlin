import { withoutUntrustedFrames } from './untrustedFrameText';

/**
 * The host's fetch_page result is a plain header block ("browser.fetch_page ok: fetch_id=… http_status=200 text_chars=53 …",
 * then URL and Title lines). The row reports the facts in it, never the header text itself. Page words stay out of the row.
 */
export function describeWebFetchResult(rawResult: string): string | null {
  const body = withoutUntrustedFrames(rawResult);
  if (!/^\s*browser\.fetch_page\b/.test(body)) return null;
  const field = (key: string): string | null => new RegExp(String.raw`(?:^|\s)${key}=(\S+)`, 'm').exec(body)?.[1] ?? null;
  const status = field('http_status'); const chars = field('text_chars'); const truncated = field('truncated');
  const title = /^Title:[ \t]*(.+)$/m.exec(body)?.[1]?.trim();
  const refused = field('popups_refused');
  const parts = [
    /\bfetch_page ok\b/.test(body) ? '' : 'fetch did not report success',
    status === null ? '' : `HTTP ${status}`,
    chars === null ? '' : `${Number(chars).toLocaleString()} characters read`,
    truncated === 'true' ? 'text truncated' : '',
    refused !== null && refused !== '0' ? `${refused} popups refused` : '',
    title ? `title ${title.length > 60 ? `${title.slice(0, 59)}…` : title}` : '',
  ].filter(Boolean);
  return parts.length > 0 ? parts.join(' · ') : null;
}
