import { Extension, InputRule } from '@tiptap/core';

/** Typing `[text](https://example.com)` turns into a link as the closing parenthesis lands. Only web and mailto targets. */
export const MarkdownLinkInput = Extension.create({
  name: 'composerMarkdownLinkInput',
  addInputRules() {
    return [new InputRule({
      find: /\[([^\]\n]+)\]\(((?:https?:\/\/|mailto:)[^\s)]+)\)$/i,
      handler: ({ state, range, match }) => {
        const link = state.schema.marks.link;
        if (link === undefined) return;
        const [, text = '', href = ''] = match;
        const { tr } = state;
        tr.replaceWith(range.from, range.to, state.schema.text(text, [link.create({ href })]));
        tr.removeStoredMark(link);
      },
    })];
  },
});
