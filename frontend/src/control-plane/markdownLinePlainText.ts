// A backslash escape is parked on a private-use code point so its character
// cannot open or close emphasis. Prose restores the literal character; a code
// span, where Markdown escapes do not apply, restores the backslash too.
const ESCAPED = 0xe000;
const park = (text: string) => text.replace(/\\([\\`*_{}[\]()#+\-.!~>|<])/g, (_, char: string) => String.fromCharCode(ESCAPED + char.charCodeAt(0)));
const restore = (text: string, prefix: string) => text.replace(/[-]/g, (char) => prefix + String.fromCharCode(char.charCodeAt(0) - ESCAPED));

const inline = (text: string) => restore(text
  .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
  .replace(/\[([^\]]+)\](?:\([^)]*\)|\[[^\]]*\])/g, '$1')
  .replace(/<((?:https?|mailto):[^>\s]+)>/g, '$1')
  .replace(/\*\*(?=\S)(.+?)(?<=\S)\*\*/g, '$1')
  .replace(/(^|\W)__(?=\S)(.+?)(?<=\S)__(?!\w)/g, '$1$2')
  .replace(/~~(?=\S)(.+?)(?<=\S)~~/g, '$1')
  .replace(/\*(?=\S)(.+?)(?<=\S)\*/g, '$1')
  .replace(/(^|\W)_(?=\S)(.+?)(?<=\S)_(?!\w)/g, '$1$2'), '');

/**
 * One Markdown line read as plain text: the block marker (heading, quote,
 * list item, task box) goes, emphasis and code ticks go, a link or image keeps
 * only its visible text. Code span contents stay verbatim. A thematic break
 * reads as empty. This is a one-line preview; full rendering stays with the
 * Markdown renderer.
 */
export function markdownLinePlainText(line: string): string {
  const quoted = line.trim().replace(/^(?:>\s?)+/, '');
  if (/^(?:[-*_]\s*){3,}$/.test(quoted)) return '';
  const block = /^#{1,6}\s+/.test(quoted) ? quoted.replace(/^#{1,6}\s+/, '').replace(/\s+#+\s*$/, '')
    : quoted.replace(/^(?:[-*+]|\d{1,9}[.)])\s+(?:\[[ xX]\]\s+)?/, '');
  const parked = park(block), parts: string[] = [];
  let last = 0;
  for (const match of parked.matchAll(/(`+)(.+?)\1(?!`)/g)) {
    const code = match[2], at = match.index ?? 0;
    parts.push(inline(parked.slice(last, at)), restore(/^ .* $/.test(code) && code.trim() ? code.slice(1, -1) : code, '\\'));
    last = at + match[0].length;
  }
  parts.push(inline(parked.slice(last)));
  return parts.join('').trim();
}
