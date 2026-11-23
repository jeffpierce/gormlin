/** The context menu's "Quote in composer" reaches the editor field by this event on its element. */
export const COMPOSER_QUOTE_EVENT = 'gormlin-composer-quote';

/** The quote goes in front of the draft: `> ` per line, a blank line, then what was already there. */
export function prependQuote(current: string, quoted: string): string {
  return current === '' ? `${quoted}\n` : `${quoted}\n\n${current}`;
}
