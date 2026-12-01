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
 * on body, not html, so a page that colors its own body still fills the whole frame with its color.
 * `gormlin-paper` is the page's own light sheet: set by the contrast check below when the artifact writes dark text
 * with no background of its own, which would otherwise be dark on dark.
 */
export function artifactThemeStyle(theme: ArtifactFrameTheme, kind: 'html' | 'svg' | 'document'): string {
  const base = `:where(html){color-scheme:${theme.scheme};color:${theme.text};font:14px/1.5 ${theme.font}}`
    + `:where(body){background-color:${theme.background}}:where(a),:where(a:visited){color:${theme.link}}`
    + `html.gormlin-paper{background-color:${theme.background};color:#1f2328}`
    + 'html.gormlin-paper body{background-color:#fff;color-scheme:light;display:flow-root}html.gormlin-paper :where(a){color:#0b57d0}';
  // An office preview's unset ("auto") text color follows the theme; colors the document names stay on their runs.
  const document = kind === 'document' ? `html body{color:${theme.text}}html.gormlin-paper body{color:#1f2328}` : '';
  // A drawing is fitted inside the frame (contain) and centered; the frame itself is sized to the drawing's shape.
  const fit = kind === 'svg' ? 'html,body{height:100%;margin:0}body{display:flex;align-items:center;justify-content:center;overflow:hidden}'
    + 'body>svg[viewBox]{display:block;width:100%;height:100%}body>svg:not([viewBox]){display:block;max-width:100%;max-height:100%}' : '';
  return `<style>${base}${document}${fit}</style>`;
}

/**
 * The page's own script (scripted frames only): it reports the page's height so the frame can fit it, and checks every
 * text color that sits on the default background (no background of its own on the way up) against that background. Below
 * WCAG AA 4.5:1 the page gets its light sheet. Colors are converted through a 1px canvas, so any CSS color form works.
 */
export function artifactFrameScript(theme: ArtifactFrameTheme): string {
  const bg = JSON.stringify(theme.background).replace(/</g, '\\u003c');
  return `<script>(function(){var B=${bg},R=document.documentElement,cv=document.createElement('canvas');cv.width=cv.height=1;`
    + "var cx=cv.getContext('2d',{willReadFrequently:true});"
    + "function px(c){if(!cx)return null;cx.clearRect(0,0,1,1);cx.fillStyle='#000';cx.fillStyle=c;cx.fillRect(0,0,1,1);return cx.getImageData(0,0,1,1).data}"
    + 'function L(p){var v=[p[0],p[1],p[2]].map(function(x){x/=255;return x<=0.03928?x/12.92:Math.pow((x+0.055)/1.055,2.4)});return 0.2126*v[0]+0.7152*v[1]+0.0722*v[2]}'
    + 'function ratio(a,b){var x=L(a),y=L(b);return (Math.max(x,y)+0.05)/(Math.min(x,y)+0.05)}'
    + 'function same(a,b){return a[0]===b[0]&&a[1]===b[1]&&a[2]===b[2]}'
    + "function size(){parent.postMessage({type:'gormlin-artifact-size',height:Math.ceil(R.getBoundingClientRect().height)},'*')}"
    + "function check(){var b=document.body;if(!b||R.classList.contains('gormlin-paper'))return;var ours=px(B),bb=px(getComputedStyle(b).backgroundColor),hb=px(getComputedStyle(R).backgroundColor);"
    + 'if(!ours||!bb||!hb||hb[3]>0||(bb[3]>0&&!same(bb,ours)))return;'
    + "var all=b.getElementsByTagName('*'),n=Math.min(all.length,3000),list=[b];for(var i=0;i<n;i++)list.push(all[i]);"
    + 'for(var j=0;j<list.length;j++){var el=list[j],t=false;for(var k=el.firstChild;k;k=k.nextSibling)if(k.nodeType===3&&/\\S/.test(k.data)){t=true;break}'
    + "if(!t||el.namespaceURI!=='http://www.w3.org/1999/xhtml')continue;var s=getComputedStyle(el);if(s.display==='none'||s.visibility==='hidden')continue;"
    + 'var own=false;for(var p=el;p&&p!==b;p=p.parentElement){var q=px(getComputedStyle(p).backgroundColor);if(q&&q[3]>0){own=true;break}}if(own)continue;'
    + "var c=px(s.color);if(c&&c[3]>0&&ratio(c,ours)<4.5){R.classList.add('gormlin-paper');size();return}}}"
    + "document.addEventListener('DOMContentLoaded',check);addEventListener('load',function(){check();size();setTimeout(check,700);"
    + 'if(window.ResizeObserver)new ResizeObserver(size).observe(R)})})()</script>';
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
