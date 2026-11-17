// The Help view's page model. docs/manual/*.md is the one source: Vite inlines
// every page as a raw string at build time, so the in-app manual and the
// repository's Markdown cannot drift apart. Page order comes from the link
// order in index.md; pages index.md does not link are appended alphabetically.

export interface HelpHeading {
  readonly level: number;
  readonly text: string;
  readonly slug: string;
  /** 1-based source line, which react-markdown reports on each heading node. */
  readonly line: number;
}

export interface HelpSection {
  readonly heading: HelpHeading | null;
  readonly body: string;
}

export interface HelpPage {
  readonly id: string;
  readonly title: string;
  readonly markdown: string;
  readonly headings: readonly HelpHeading[];
  readonly sections: readonly HelpSection[];
  readonly slugByLine: ReadonlyMap<number, string>;
}

const sources = import.meta.glob('../../../docs/manual/*.md', { query: '?raw', import: 'default', eager: true });

export const HELP_HOME = 'index';

/** Plain text of one line of inline Markdown (code, links, emphasis removed). */
export function plainInline(text: string): string {
  return text
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/<!--.*?-->/g, '')
    .replace(/[`*_~]/g, '')
    .trim();
}

/** GitHub-style heading anchor: lower-case, punctuation dropped, spaces to hyphens. */
export function slugify(text: string): string {
  return plainInline(text).toLowerCase().replace(/[^\p{L}\p{N}\s_-]/gu, '').trim().replace(/\s/g, '-');
}

/** One page of Markdown with its headings and their anchors; a local document is read the same way. */
export function parsePage(id: string, markdown: string): HelpPage {
  const headings: HelpHeading[] = [];
  const sections: { heading: HelpHeading | null; lines: string[] }[] = [{ heading: null, lines: [] }];
  const used = new Map<string, number>();
  let fence: string | null = null;
  markdown.split(/\r?\n/).forEach((line, index) => {
    const marker = /^\s*(```+|~~~+)/.exec(line);
    if (marker !== null) {
      if (fence === null) fence = marker[1][0];
      else if (marker[1][0] === fence) fence = null;
    }
    const match = fence === null && marker === null ? /^(#{1,4})\s+(.+?)\s*#*\s*$/.exec(line) : null;
    if (match === null) {
      sections[sections.length - 1].lines.push(line);
      return;
    }
    const text = plainInline(match[2]);
    const base = slugify(match[2]);
    const seen = used.get(base) ?? 0;
    used.set(base, seen + 1);
    const heading: HelpHeading = { level: match[1].length, text, slug: seen === 0 ? base : `${base}-${seen}`, line: index + 1 };
    headings.push(heading);
    sections.push({ heading, lines: [] });
  });
  const first = headings.find((heading) => heading.level === 1);
  return {
    id,
    title: first?.text ?? id,
    markdown,
    headings,
    sections: sections.map((section) => ({ heading: section.heading, body: section.lines.join('\n') })),
    slugByLine: new Map(headings.map((heading) => [heading.line, heading.slug])),
  };
}

function build(): readonly HelpPage[] {
  const byId = new Map<string, HelpPage>();
  for (const [path, markdown] of Object.entries(sources)) {
    const id = /([^/\\]+)\.md$/.exec(path)?.[1];
    if (id !== undefined) byId.set(id, parsePage(id, markdown));
  }
  const ordered: HelpPage[] = [];
  const take = (id: string): void => {
    const page = byId.get(id);
    if (page !== undefined) { ordered.push(page); byId.delete(id); }
  };
  take(HELP_HOME);
  const index = ordered[0];
  if (index !== undefined) {
    for (const match of index.markdown.matchAll(/\]\((?:\.\/)?([a-z0-9-]+)\.md(?:#[^)]*)?\)/g)) take(match[1]);
  }
  [...byId.keys()].sort().forEach(take);
  return ordered;
}

export const HELP_PAGES: readonly HelpPage[] = build();

export function helpPage(id: string): HelpPage | undefined {
  return HELP_PAGES.find((page) => page.id === id);
}
