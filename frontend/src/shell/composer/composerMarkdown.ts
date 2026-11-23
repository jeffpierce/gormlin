import type { Editor, JSONContent } from '@tiptap/core';
import { Selection } from '@tiptap/pm/state';
import { Fragment, Slice } from '@tiptap/pm/model';
import type { EditorView } from '@tiptap/pm/view';
import { reportActiveUIEvent } from '../../diagnostic/uiEvent';

export function causeText(error: unknown): string {
  return error instanceof Error ? `${error.name}: ${error.message}` : String(error);
}

/** One warn line per failure; the message itself is never lost (callers fall back to plain text). */
export function composerWarn(event: string, error: unknown, fields: Record<string, string | number | boolean | null> = {}): void {
  reportActiveUIEvent({ level: 'warn', event, surface: 'shell', cause: causeText(error), fields });
}

/** Lines of plain text as a document, for when markdown parsing fails: what was typed stays typed. */
export function plainTextDoc(text: string): JSONContent {
  return { type: 'doc', content: text.split(/\r?\n/).map((line) => (line === '' ? { type: 'paragraph' } : { type: 'paragraph', content: [{ type: 'text', text: line }] })) };
}

/** Blocks with nothing in them (a blank paragraph, an empty list item) say nothing in a message; the serializer would write `&nbsp;` for them. */
function withoutEmptyBlocks(node: JSONContent): JSONContent | null {
  if (node.type === 'text' || node.type === 'hardBreak') return node;
  const content = (node.content ?? []).map(withoutEmptyBlocks).filter((child): child is JSONContent => child !== null);
  if (node.type !== 'doc' && content.length === 0) return null;
  return { ...node, content };
}

/** The draft as markdown, the form the host and the model take. A document with no text is ''. */
export function serializeDraft(editor: Editor): string {
  const text = editor.state.doc.textContent;
  if (text.trim() === '') return '';
  try {
    const pruned = withoutEmptyBlocks(editor.getJSON());
    return (editor.markdown?.serialize(pruned ?? { type: 'doc', content: [] }) ?? editor.getMarkdown()).trimEnd();
  } catch (error) {
    composerWarn('composer.markdown.serialize_failed', error, { chars: text.length });
    return editor.getText({ blockSeparator: '\n' });
  }
}
/** Replaces the document with a draft the host set (tab switch, Escape restore, edit and resend, slash insert), caret at the end. */
export function applyDraft(editor: Editor, markdown: string): void {
  try {
    editor.chain().setMeta('addToHistory', false).setContent(markdown, { contentType: 'markdown', emitUpdate: false }).run();
  } catch (error) {
    composerWarn('composer.markdown.parse_failed', error, { chars: markdown.length, where: 'set_draft' });
    editor.chain().setMeta('addToHistory', false).setContent(plainTextDoc(markdown), { emitUpdate: false }).run();
  }
  const { state, view } = editor;
  view.dispatch(state.tr.setSelection(Selection.atEnd(state.doc)).setMeta('addToHistory', false));
}

/** Pasted plain text is read as markdown, so pasting a list or a fenced block renders as it would typed. */
export function clipboardTextParser(editor: Editor, text: string, view: EditorView): Slice {
  let json: JSONContent;
  try {
    json = editor.markdown?.parse(text) ?? plainTextDoc(text);
  } catch (error) {
    composerWarn('composer.markdown.parse_failed', error, { chars: text.length, where: 'paste' });
    json = plainTextDoc(text);
  }
  return new Slice(Fragment.from(view.state.schema.nodeFromJSON(json).content), 0, 0);
}

const SENTINEL = 'a_b <c> & C:\\x *y';

/**
 * The markdown manager HTML-encodes `<`, `>` and `&` and backslash-escapes `\ ` * _ [ ] ~` in plain text. That is right for a
 * document, wrong for a message: `a && b`, `snake_case`, `List<T>` and `C:\dir` must reach the model as typed. Marks and
 * nodes (bold, code, lists, links) still serialize by the extensions; only the text-node encoder is replaced. It is a
 * private method of the exact pinned version, so a sentinel proves the patch took and a warn line says when it did not.
 */
export function keepTypedTextLiteral(editor: Editor): void {
  const manager = editor.markdown as unknown as { encodeTextForMarkdown?: (text: string) => string } | undefined;
  if (manager === undefined || typeof manager.encodeTextForMarkdown !== 'function') {
    composerWarn('composer.markdown.literal_text_unpatched', 'MarkdownManager.encodeTextForMarkdown not found; sent text may carry markdown escapes');
    return;
  }
  manager.encodeTextForMarkdown = (text) => text;
  const back = editor.markdown?.serialize({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: SENTINEL }] }] });
  if (back?.trim() !== SENTINEL) composerWarn('composer.markdown.literal_text_unpatched', 'sentinel text did not serialize unchanged', { got: (back ?? '').slice(0, 64) });
}