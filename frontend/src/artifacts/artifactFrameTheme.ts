/**
 * The app's theme as concrete values for an artifact's sandboxed page. A srcdoc frame is its own document: it cannot read
 * the shell's CSS variables, and with no color-scheme of its own Chromium paints it light (white canvas, black text)
 * inside a dark app. So the shell's tokens are read here and written into the page as low-specificity defaults.
 */
export interface ArtifactFrameTheme {
  readonly scheme: 'dark' | 'light';
  readonly background: string; // --color-surface-base
  readonly text: string; // --color-text-primary
  readonly link: string; // --color-link
  readonly font: string; // --font-sans
}

// tokens/colors.css, design.css and typography.css at the time of writing: used only where the shell cannot be read.
const FALLBACK: ArtifactFrameTheme = { scheme: 'dark', background: 'oklch(0.15 0.01 260)', text: 'oklch(0.95 0.01 260)',
  link: 'oklch(0.77 0.22 275)', font: "'Inter', 'Segoe UI', system-ui, sans-serif" };

// A token value goes into a <style> block, so only plain color/font syntax is accepted from it.
const SAFE = /^[\w\s#().,%'"/+-]{1,200}$/;

export function artifactFrameTheme(): ArtifactFrameTheme {
  if (typeof document === 'undefined' || typeof getComputedStyle !== 'function') return FALLBACK;
  const style = getComputedStyle(document.documentElement);
  const read = (name: string, fallback: string): string => {
    const value = style.getPropertyValue(name).trim();
    return value !== '' && SAFE.test(value) && !/<|\/\*/.test(value) ? value : fallback;
  };
  const scheme = /\blight\b/.test(style.colorScheme) && !/\bdark\b/.test(style.colorScheme) ? 'light' : 'dark';
  return { scheme, background: read('--color-surface-base', FALLBACK.background), text: read('--color-text-primary', FALLBACK.text),
    link: read('--color-link', FALLBACK.link), font: read('--font-sans', FALLBACK.font) };
}

/**
 * Defaults for the page, at zero specificity (:where) so anything the artifact styles itself wins. The background sits
 * on body, not html, so a page that colors its own body still fills the whole frame with its color. There is no light
 * sheet: a page that names dark text keeps the app's surface and artifactFrameScript lifts those colors instead.
 */
export function artifactThemeStyle(theme: ArtifactFrameTheme, kind: 'html' | 'svg' | 'document'): string {
  const base = `:where(html){color-scheme:${theme.scheme};color:${theme.text};font:14px/1.5 ${theme.font}}`
    + `:where(a),:where(a:visited){color:${theme.link}}`;
  // The body's surface is its own sheet: a page that paints its own html and leaves body clear has it switched off by
  // the frame script, so the page shows as authored instead of a dark body over its light html (jeff:218 C).
  const surface = `<style data-gormlin-theme-body>:where(body){background-color:${theme.background}}</style>`;
  // An office preview's unset ("auto") text color follows the theme; colors the document names stay on their runs.
  const document = kind === 'document' ? `html body{color:${theme.text}}` : '';
  // A drawing is fitted inside the frame (contain) and centered; the frame itself is sized to the drawing's shape.
  const fit = kind === 'svg' ? 'html,body{height:100%;margin:0}body{display:flex;align-items:center;justify-content:center;overflow:hidden}'
    + 'body>svg[viewBox]{display:block;width:100%;height:100%}body>svg:not([viewBox]){display:block;max-width:100%;max-height:100%}' : '';
  return `<style>${base}${document}${fit}</style>${surface}`;
}

/** A drawing's natural width and height, from its first <svg> tag (width/height in px, else the viewBox). */
export function svgNaturalSize(markup: string): { width: number; height: number } | null {
  const tag = /<svg\b[^>]*>/i.exec(markup)?.[0];
  if (!tag) return null;
  const attr = (name: string): string | undefined => new RegExp(`\\s${name}\\s*=\\s*["']([^"']*)["']`, 'i').exec(tag)?.[1];
  const px = (value: string | undefined): number => { const m = /^\s*([\d.]+)\s*(px)?\s*$/.exec(value ?? ''); return m ? Number(m[1]) : NaN; };
  const box = (attr('viewBox') ?? '').trim().split(/[\s,]+/).map(Number);
  let width = px(attr('width')); let height = px(attr('height'));
  if (!(width > 0 && height > 0) && box.length === 4 && box[2] > 0 && box[3] > 0) { width = box[2]; height = box[3]; }
  return width > 0 && height > 0 && Number.isFinite(width) && Number.isFinite(height) ? { width, height } : null;
}
