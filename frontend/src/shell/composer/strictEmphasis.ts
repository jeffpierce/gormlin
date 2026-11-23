import { markInputRule } from '@tiptap/core';
import Bold from '@tiptap/extension-bold';
import HardBreak from '@tiptap/extension-hard-break';
import Italic from '@tiptap/extension-italic';

// The stock rules take `2 * 3 * 4` as italic " 3 ". Markdown itself does not: the opening delimiter must touch the
// text and so must the closing one. Same shape as the stock rules (delimiters in group 1, the text last).
const BOLD_STAR = /(?:^|\s)(\*\*(?!\s)([^*]*[^\s*])\*\*)$/;
const BOLD_UNDERSCORE = /(?:^|\s)(__(?!\s)([^_]*[^\s_])__)$/;
const ITALIC_STAR = /(?:^|\s)(\*(?![\s*])([^*]*[^\s*])\*)$/;
const ITALIC_UNDERSCORE = /(?:^|\s)(_(?![\s_])([^_]*[^\s_])_)$/;

export const StrictBold = Bold.extend({
  addInputRules() {
    return [markInputRule({ find: BOLD_STAR, type: this.type }), markInputRule({ find: BOLD_UNDERSCORE, type: this.type })];
  },
});

export const StrictItalic = Italic.extend({
  addInputRules() {
    return [markInputRule({ find: ITALIC_STAR, type: this.type }), markInputRule({ find: ITALIC_UNDERSCORE, type: this.type })];
  },
});

// Shift+Enter is a plain newline in the message, as it was in the plain field (the stock form is two spaces and a newline).
export const NewlineBreak = HardBreak.extend({ renderMarkdown: () => '\n' });