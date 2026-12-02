import { artifactFrameTheme, artifactThemeStyle, type ArtifactFrameTheme } from '../artifacts/artifactFrameTheme';
import { artifactFrameScript } from '../artifacts/artifactFrameScript';

export { artifactToolResult, isHostArtifactId } from './artifactResultParse';
export type { ArtifactToolResult } from './artifactResultParse';

/**
 * The sandboxed page for an artifact's markup: the enforced CSP, the app theme as defaults (artifactFrameTheme), the
 * error reporter and the fit/contrast script, then the authored source. `document` is an office preview's HTML.
 */
export function artifactPreviewDocument(content: string, kind: 'html' | 'svg' | 'document', theme: ArtifactFrameTheme = artifactFrameTheme()): string {
  const csp = "default-src 'none'; script-src 'unsafe-inline' data:; style-src 'unsafe-inline' data:; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'; navigate-to 'none'";
  const report = `<script>addEventListener('error',e=>parent.postMessage({type:'gormlin-artifact-error',message:String(e.message||'Page script failed')},'*'));addEventListener('unhandledrejection',e=>parent.postMessage({type:'gormlin-artifact-error',message:String(e.reason||'Page script failed')},'*'))<\/script>`;
  const source = kind === 'svg' && !/<html\b/i.test(content) && !/<svg\b/i.test(content) ? `<svg xmlns="http://www.w3.org/2000/svg">${content}</svg>` : content;
  const meta = `<meta http-equiv="Content-Security-Policy" content="${csp}">`;
  // The theme goes first in head: the defaults are zero-specificity, so authored styles after them win.
  // Never search or splice authored source for a head tag: text that looks
  // like markup can appear in comments, titles, scripts, or other raw text.
  // Multiple CSP policies are enforced together, so an authored policy can
  // restrict this preview but cannot loosen the policy installed here.
  return `<!doctype html><html><head>${meta}<meta name="color-scheme" content="${theme.scheme}">${artifactThemeStyle(theme, kind)}${report}${artifactFrameScript(theme)}</head><body>${source}</body></html>`;
}
