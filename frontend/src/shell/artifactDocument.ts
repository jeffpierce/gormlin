export { artifactToolResult, isHostArtifactId } from './artifactResultParse';
export type { ArtifactToolResult } from './artifactResultParse';

export function artifactPreviewDocument(content: string, kind: 'html' | 'svg'): string {
  const csp = "default-src 'none'; script-src 'unsafe-inline' data:; style-src 'unsafe-inline' data:; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'; navigate-to 'none'";
  const report = `<script>addEventListener('error',e=>parent.postMessage({type:'gormlin-artifact-error',message:String(e.message||'Page script failed')},'*'));addEventListener('unhandledrejection',e=>parent.postMessage({type:'gormlin-artifact-error',message:String(e.reason||'Page script failed')},'*'))<\/script>`;
  const source = kind === 'svg' && !/<html\b/i.test(content) && !/<svg\b/i.test(content) ? `<svg xmlns="http://www.w3.org/2000/svg">${content}</svg>` : content;
  const meta = `<meta http-equiv="Content-Security-Policy" content="${csp}">`;
  // A bare SVG scales to the frame instead of overflowing it.
  const fit = kind === 'svg' ? '<style>body{margin:0}body>svg{max-width:100%;height:auto}</style>' : '';
  // Never search or splice authored source for a head tag: text that looks
  // like markup can appear in comments, titles, scripts, or other raw text.
  // Multiple CSP policies are enforced together, so an authored policy can
  // restrict this preview but cannot loosen the policy installed here.
  return `<!doctype html><html><head>${meta}${fit}${report}</head><body>${source}</body></html>`;
}
