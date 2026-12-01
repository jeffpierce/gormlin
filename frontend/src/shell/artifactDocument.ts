export interface ArtifactDocument {
  readonly id: string; readonly version: number; readonly title: string; readonly kind: 'html' | 'svg' | 'markdown' | 'mermaid';
  readonly digest: string; readonly size: number; readonly conversation: string; readonly author_agent: string; readonly operation_id: string; readonly content: string;
}

export function artifactDocument(value: unknown): ArtifactDocument | null {
  if (typeof value !== 'string') return null;
  let row: unknown; try { row = JSON.parse(value); } catch { return null; }
  if (typeof row !== 'object' || row === null || Array.isArray(row)) return null;
  const item = row as Record<string, unknown>;
  if (typeof item.id !== 'string' || !/^[a-z0-9]{32}$/.test(item.id) || typeof item.version !== 'number'
    || typeof item.title !== 'string' || !['html', 'svg', 'markdown', 'mermaid'].includes(String(item.kind))
    || typeof item.digest !== 'string' || !/^[a-f0-9]{64}$/.test(item.digest) || typeof item.size !== 'number'
    || typeof item.content !== 'string' || item.size !== new TextEncoder().encode(item.content).length) return null;
  return item as unknown as ArtifactDocument;
}

export function artifactToolResultDocument(toolName: string, value: unknown): ArtifactDocument | null {
  return toolName === 'artifact' ? artifactDocument(value) : null;
}

export function artifactPreviewDocument(content: string, kind: 'html' | 'svg'): string {
  const csp = "default-src 'none'; script-src 'unsafe-inline' data:; style-src 'unsafe-inline' data:; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'; navigate-to 'none'";
  const report = `<script>addEventListener('error',e=>parent.postMessage({type:'gormlin-artifact-error',message:String(e.message||'Page script failed')},'*'));addEventListener('unhandledrejection',e=>parent.postMessage({type:'gormlin-artifact-error',message:String(e.reason||'Page script failed')},'*'))<\/script>`;
  const source = kind === 'svg' && !/<html\b/i.test(content) && !/<svg\b/i.test(content) ? `<svg xmlns="http://www.w3.org/2000/svg">${content}</svg>` : content;
  const meta = `<meta http-equiv="Content-Security-Policy" content="${csp}">`;
  // Never search or splice authored source for a head tag: text that looks
  // like markup can appear in comments, titles, scripts, or other raw text.
  // Multiple CSP policies are enforced together, so an authored policy can
  // restrict this preview but cannot loosen the policy installed here.
  return `<!doctype html><html><head>${meta}${report}</head><body>${source}</body></html>`;
}
