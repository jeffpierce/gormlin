type Row = Record<string, unknown>;
function row(value: unknown): Row | null { return typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Row : null; }
function parse(value: string | undefined): Row | null {
  if (!value || value.length > 128_000) return null;
  try { const parsed: unknown = JSON.parse(value); return row(parsed); } catch { return null; }
}
function label(n: number, name: string): string { return `${n} ${name}${n === 1 ? '' : 's'}`; }

export function describeMcpResult(action: string, rawArguments: unknown, rawResult: string | undefined, rawMetadata?: unknown): string {
  const args = row(rawArguments); const result = parse(rawResult);
  const hostMeta = row(rawMetadata) ?? parse(typeof rawMetadata === 'string' ? rawMetadata : undefined);
  if (!result && action === 'call' && hostMeta) {
    const server = typeof hostMeta.server === 'string' ? ` · ${hostMeta.server}` : '';
    if (hostMeta.is_error === true) return `Remote tool reported an error${rawResult ? `: ${rawResult.replace(/\s+/g, ' ').trim().slice(0, 100)}` : ''}${server}`;
    if (typeof hostMeta.content_block_count === 'number') return `Remote tool returned ${label(hostMeta.content_block_count, 'content block')}${server}`;
  }
  if (!result) return '';
  const server = typeof (hostMeta?.server ?? result.server ?? args?.server ?? args?.server_name) === 'string' ? String(hostMeta?.server ?? result.server ?? args?.server ?? args?.server_name) : '';
  const suffix = server ? ` · ${server}` : '';
  if (action === 'status') {
    const servers = Array.isArray(result.servers) ? result.servers.map(row).filter((x): x is Row => x !== null) : [];
    if (!Array.isArray(result.servers)) return '';
    const connected = servers.filter((s) => s.state === 'connected').length;
    const failed = servers.filter((s) => s.state === 'failed').length;
    return `${label(servers.length, 'server')}: ${label(connected, 'connected')}${failed ? ` · ${label(failed, 'failed')}` : ''}`;
  }
  if (action === 'enable' || action === 'disable' || action === 'reconnect') {
    const state = typeof result.state === 'string' ? result.state : '';
    if (state) return `Server is ${state}${suffix}`;
  }
  if (action === 'list_tools') {
    const returned = result.returned_count; const total = result.tool_count; const omitted = result.omitted_count;
    if (typeof returned === 'number' && typeof total === 'number') return `${label(returned, 'tool')} shown of ${total}${typeof omitted === 'number' && omitted ? ` · ${omitted} oversized descriptors omitted` : ''}${result.truncated === true ? ' · more catalog pages available' : ''}${suffix}`;
  }
  if (action === 'read_result' && typeof result.returned_bytes === 'number') return `Read ${label(result.returned_bytes, 'byte')}${result.complete === true ? ' · complete' : ` · more bytes at offset ${typeof result.next_offset === 'number' ? result.next_offset : 'not reported'}`}`;
  if (action === 'call') {
    const remoteError = result.isError === true || result.is_error === true || hostMeta?.is_error === true;
    if (remoteError) {
      const nested = row(result.content);
      const blocks = Array.isArray(result.blocks) ? result.blocks : Array.isArray(nested?.blocks) ? nested.blocks : [];
      const cause = blocks.map(row).find((x): x is Row => x !== null && x.type === 'text' && typeof x.text === 'string');
      const readable = typeof cause?.text === 'string' ? cause.text.replace(/\s+/g, ' ').trim().slice(0, 100) : '';
      return `Remote tool reported an error${readable ? `: ${readable}` : ''}${suffix}`;
    }
    const content = Array.isArray(result.content) ? result.content.map(row).filter((x): x is Row => x !== null)
      : Array.isArray(result.blocks) ? result.blocks.map(row).filter((x): x is Row => x !== null) : [];
    if (Array.isArray(result.content) || Array.isArray(result.blocks)) {
      const kinds = new Map<string, number>();
      for (const block of content) { const kind = typeof block.type === 'string' ? block.type : 'not_reported'; kinds.set(kind, (kinds.get(kind) ?? 0) + 1); }
      const detail = [...kinds].map(([kind, count]) => label(count, `${kind} block`)).join(', ');
      const count = typeof hostMeta?.content_block_count === 'number' ? hostMeta.content_block_count : content.length;
      return `Remote tool returned ${label(count, 'content block')}${detail ? ` · ${detail}` : ''}${suffix}`;
    }
    if (typeof hostMeta?.content_block_count === 'number') return `Remote tool returned ${label(hostMeta.content_block_count, 'content block')}${suffix}`;
  }
  return '';
}
