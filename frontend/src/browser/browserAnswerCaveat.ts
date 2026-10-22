// A retained answer's Markdown is the only source of a caveat. This module
// never invents one: it recognizes the GitHub-style alert a model may write
// (`> [!CAUTION] ...` / `[!WARNING]` / `[!IMPORTANT]`) as the leading text of
// a blockquote's first paragraph, strips that marker token, and tags the
// blockquote so BrowserAnswerMarkdown can render the mock's amber "ONE
// CAVEAT I COULD NOT VERIFY" callout instead of a plain quote. Text the
// model did not write is never added to the callout body.
export const CAVEAT_MARKER = /^\[!(?:caution|warning|important)\]\s*/i;
export const CAVEAT_CLASS = 'browser-answer-markdown__quote--caveat';

interface MdNode {
  type: string;
  value?: string;
  children?: MdNode[];
  data?: { hProperties?: Record<string, unknown> };
}

function markBlockquote(node: MdNode): void {
  const paragraph = node.children?.find((child) => child.type === 'paragraph');
  const marker = paragraph?.children?.[0];
  if (marker?.type !== 'text' || typeof marker.value !== 'string' || !CAVEAT_MARKER.test(marker.value)) return;
  marker.value = marker.value.replace(CAVEAT_MARKER, '');
  if (marker.value === '' && paragraph?.children) {
    paragraph.children.shift();
    if (paragraph.children[0]?.type === 'break') paragraph.children.shift();
  }
  node.data = { ...node.data, hProperties: { ...node.data?.hProperties, className: [CAVEAT_CLASS] } };
}

function walk(node: MdNode): void {
  if (node.type === 'blockquote') markBlockquote(node);
  node.children?.forEach(walk);
}

/** remark plugin: tag a leading `[!CAUTION]`/`[!WARNING]`/`[!IMPORTANT]` blockquote as a caveat callout. */
export function remarkCaveatBlockquote() {
  return (tree: MdNode): void => walk(tree);
}
