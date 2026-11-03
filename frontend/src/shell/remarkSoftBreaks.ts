// A newline inside a paragraph is a line break in the transcript, not the
// CommonMark soft-break space: models and host messages write one item per
// line. Only plain text nodes are split; code and inline code are untouched.
interface MdNode { type: string; value?: string; children?: MdNode[] }

function split(node: MdNode): void {
  const kids = node.children;
  if (!kids) return;
  const out: MdNode[] = [];
  for (const kid of kids) {
    if (kid.type === 'text' && typeof kid.value === 'string' && kid.value.includes('\n')) {
      kid.value.split('\n').forEach((line, i) => {
        if (i > 0) out.push({ type: 'break' });
        if (line !== '') out.push({ type: 'text', value: line });
      });
      continue;
    }
    if (kid.type !== 'code' && kid.type !== 'inlineCode') split(kid);
    out.push(kid);
  }
  node.children = out;
}

export function remarkSoftBreaks() {
  return (tree: MdNode): void => split(tree);
}
