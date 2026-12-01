/** The most source text the viewer loads for highlighting: the same 1 MiB the host cuts a text preview at. */
export const SOURCE_LIMIT = 1 << 20;

export interface SourceText { text: string; truncated: boolean; }

/**
 * Reads at most `limit` bytes of an object as text, never the whole body: it asks for a Range, and
 * stops reading (and cancels the body) at the limit even when the server answers 200 with everything.
 * `truncated` is true when the object had more than was read.
 */
export async function fetchSourceText(url: string, opts: { size?: number; limit?: number; fetcher?: typeof fetch } = {}): Promise<SourceText> {
  const { size, limit = SOURCE_LIMIT, fetcher = fetch } = opts;
  const response = await fetcher(url, { headers: { Range: `bytes=0-${limit - 1}` } });
  if (!response.ok) throw new Error(`http_${response.status}`);
  const partial = response.status === 206;
  const total = Number(/\/(\d+)$/.exec(response.headers.get('Content-Range') ?? '')?.[1] ?? Number.NaN);
  if (!response.body) {
    const body = await response.text();
    return body.length > limit ? { text: body.slice(0, limit), truncated: true } : { text: body, truncated: false };
  }
  const reader = response.body.getReader();
  const decoder = new TextDecoder('utf-8');
  let read = 0; let text = ''; let truncated = (size ?? 0) > limit || (partial && Number.isFinite(total) && total > limit);
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    const room = limit - read;
    if (value.byteLength > room) {
      text += decoder.decode(value.subarray(0, room), { stream: true });
      truncated = true;
      await reader.cancel();
      return { text, truncated };
    }
    text += decoder.decode(value, { stream: true });
    read += value.byteLength;
  }
  return { text: text + decoder.decode(), truncated };
}
