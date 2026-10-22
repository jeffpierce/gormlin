/** Gormlin wraps untrusted tool content in a host security frame before the
 * model sees it (internal/untrustedcontent: one header line, then BEGIN/END
 * markers tagged with a per-frame nonce). People read the enclosed content;
 * Technical details keep the exact framed text. The END marker must repeat the
 * BEGIN marker's nonce, so page text cannot close a frame early. Older browser
 * results used a nonce-less frame and are still unwrapped for history. */
const NONCE_FRAME = /SECURITY FRAME source=[^\n]*\nBEGIN UNTRUSTED CONTENT \[frame=([0-9a-f]{32})\]\n([\s\S]*?)\nEND UNTRUSTED CONTENT \[frame=\1\]/g;
const LEGACY_BEGIN = '\nBEGIN UNTRUSTED WEB CONTENT\n';
const LEGACY_END = '\nEND UNTRUSTED WEB CONTENT';

export function withoutUntrustedFrames(text: string): string {
  if (!text.includes('SECURITY FRAME')) return text;
  if (text.startsWith('SECURITY FRAME [browser.') && text.includes(LEGACY_BEGIN) && text.endsWith(LEGACY_END)) {
    return text.slice(text.indexOf(LEGACY_BEGIN) + LEGACY_BEGIN.length, -LEGACY_END.length);
  }
  return text.replace(NONCE_FRAME, (_frame: string, _nonce: string, content: string) => content);
}
