import type { Extensions } from '@tiptap/core';
import { Placeholder } from '@tiptap/extensions';
import { Markdown } from '@tiptap/markdown';
import StarterKit from '@tiptap/starter-kit';
import { MarkdownLinkInput } from './markdownLinkInput';
import { NewlineBreak, StrictBold, StrictItalic } from './strictEmphasis';

/**
 * What the composer can hold is what markdown can say: paragraphs, headings, bold, italic, strike, inline code,
 * code blocks, block quotes, bullet and numbered lists, links. Underline and rules have no markdown form, so they are off.
 * StarterKit's markdown input rules render as you type; its list items continue on Enter, end on an empty item,
 * and indent and outdent on Tab and Shift+Tab (Tab on a first item falls through, so the keyboard is never trapped).
 * Single newlines stay line breaks, as they were in the plain field.
 */
export function composerExtensions(placeholder: () => string): Extensions {
  return [
    StarterKit.configure({
      bold: false,
      hardBreak: false,
      italic: false,
      underline: false,
      horizontalRule: false,
      trailingNode: false,
      link: { openOnClick: false, autolink: false, linkOnPaste: false },
    }),
    Markdown.configure({ markedOptions: { breaks: true } }),
    Placeholder.configure({ placeholder, showOnlyWhenEditable: false }),
    NewlineBreak,
    StrictBold,
    StrictItalic,
    MarkdownLinkInput,
  ];
}
