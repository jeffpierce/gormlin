import { unified } from 'unified';
import remarkParse from 'remark-parse';
import remarkGfm from 'remark-gfm';

export interface BrowserAnswerSource { readonly href: string; readonly label: string; }
interface MarkdownNode {
  readonly type: string;
  readonly url?: string;
  readonly identifier?: string;
  readonly value?: string;
  readonly alt?: string | null;
  readonly children?: readonly MarkdownNode[];
}

const parser = unified().use(remarkParse).use(remarkGfm);

export function normalizeAnswerLink(value: string | undefined): string | null {
  if (!value) return null;
  try {
    const url = new URL(value);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
  } catch { return null; }
}

function labelOf(node: MarkdownNode): string {
  if (node.type === 'image' || node.type === 'imageReference') return node.alt ?? '';
  return node.value ?? node.children?.map(labelOf).join('') ?? '';
}

/** Number only links actually present in retained Markdown prose, never code or unreferenced definitions. */
export function browserAnswerSources(text: string): readonly BrowserAnswerSource[] {
  const tree: MarkdownNode = parser.parse(text);
  const definitions = new Map<string, string>();
  const visitDefinitions = (node: MarkdownNode): void => {
    if (node.type === 'definition' && node.identifier && node.url && !definitions.has(node.identifier)) {
      definitions.set(node.identifier, node.url);
    }
    node.children?.forEach(visitDefinitions);
  };
  visitDefinitions(tree);
  const sources: BrowserAnswerSource[] = [];
  const seen = new Set<string>();
  const visitLinks = (node: MarkdownNode): void => {
    if (['code', 'inlineCode', 'html', 'image', 'imageReference', 'definition'].includes(node.type)) return;
    const href = normalizeAnswerLink(node.type === 'link' ? node.url
      : node.type === 'linkReference' && node.identifier ? definitions.get(node.identifier) : undefined);
    if (href && !seen.has(href)) { seen.add(href); sources.push({ href, label: labelOf(node).trim() || href }); }
    node.children?.forEach(visitLinks);
  };
  visitLinks(tree);
  return sources;
}
