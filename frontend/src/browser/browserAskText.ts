// The text an address-bar ask sends to an agent, and the page it is about.
// An ask is the question, then the page line when it is about a page, then the
// caveat instruction (the answer's "could not verify" block, browserAnswerCaveat.ts).

export const ASK_PAGE_LINE = '\n\nObserved page URL: ';
export const ASK_CAVEAT_INSTRUCTION = '\n\nEnd your answer with one blockquote that begins "> [!CAUTION]"';

/** The question a sent ask carried: its text before the page line and the caveat instruction. */
export function askQuestionOf(sent: string): string {
  const cuts = [sent.indexOf(ASK_PAGE_LINE), sent.indexOf(ASK_CAVEAT_INSTRUCTION)].filter((at) => at >= 0);
  return cuts.length === 0 ? sent : sent.slice(0, Math.min(...cuts));
}

/**
 * The address of a page an agent can be asked about, or '' when the tab shows
 * none: a blank tab, Gormlin Home or another of Gormlin's own documents.
 */
export function askablePage(url: string | undefined): string {
  const address = (url ?? '').trim();
  return address === '' || /^(?:about|gormlin):/i.test(address) ? '' : address;
}
