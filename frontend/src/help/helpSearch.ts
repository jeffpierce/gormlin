import { HELP_PAGES, plainInline, type HelpPage } from './helpPages';

export interface HelpHit {
  readonly page: HelpPage;
  /** Anchor of the section the match is in; null for text above a page's first heading. */
  readonly slug: string | null;
  readonly heading: string;
  readonly snippet: string;
  readonly score: number;
}

const MAX_HITS = 40;

/** A section's text as plain prose: table pipes, rules, list and quote markers, code fences and emphasis removed. */
function plainBody(markdown: string): string {
  const lines: string[] = [];
  for (const raw of markdown.split(/\r?\n/)) {
    const line = raw.trim();
    if (/^(```|~~~)/.test(line) || /^[|\s:-]+$/.test(line)) continue;
    const text = plainInline(line.replace(/^(?:[>*+-]|\d+[.)])\s+/, '').replace(/\|/g, ' '));
    if (text !== '') lines.push(text);
  }
  return lines.join(' ').replace(/\s+/g, ' ').trim();
}
const SNIPPET_RADIUS = 70;

function snippetAround(text: string, term: string): string {
  const at = text.toLowerCase().indexOf(term);
  if (at < 0) return text.slice(0, SNIPPET_RADIUS * 2).trim();
  const start = Math.max(0, at - SNIPPET_RADIUS);
  const end = Math.min(text.length, at + term.length + SNIPPET_RADIUS);
  return `${start > 0 ? '… ' : ''}${text.slice(start, end).trim()}${end < text.length ? ' …' : ''}`;
}

/** Every word must appear in a section; sections whose heading matches rank first. */
export function searchHelp(query: string, pages: readonly HelpPage[] = HELP_PAGES): readonly HelpHit[] {
  const terms = query.toLowerCase().split(/\s+/).filter((term) => term.length > 0);
  if (terms.length === 0) return [];
  const hits: HelpHit[] = [];
  for (const page of pages) {
    for (const section of page.sections) {
      // Text above a page's first heading is empty in every page; it would only echo the title.
      if (section.heading === null && section.body.trim() === '') continue;
      const title = section.heading?.text ?? page.title;
      const body = plainBody(section.body);
      const haystackTitle = `${page.title} ${title}`.toLowerCase();
      const haystackBody = body.toLowerCase();
      if (!terms.every((term) => haystackTitle.includes(term) || haystackBody.includes(term))) continue;
      let score = 0;
      for (const term of terms) {
        if (haystackTitle.includes(term)) score += 10;
        score += Math.min(8, haystackBody.split(term).length - 1);
      }
      const lead = terms.find((term) => haystackBody.includes(term));
      hits.push({
        page,
        slug: section.heading === null || section.heading.level === 1 ? null : section.heading.slug,
        heading: title,
        snippet: lead === undefined ? body.slice(0, SNIPPET_RADIUS * 2).trim() : snippetAround(body, lead),
        score,
      });
    }
  }
  return hits.sort((a, b) => b.score - a.score).slice(0, MAX_HITS);
}
