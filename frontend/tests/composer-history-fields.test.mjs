import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const storageKey = 'gormlin.composer.history.v1';

for (const kind of ['rich', 'plain']) {
  test(`${kind} composer routes history keys through the production field`, async () => {
    const dom = new JSDOM('<div id="root"></div>', { pretendToBeVisual: true, url: 'https://composer.test/' });
    for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'MutationObserver', 'navigator', 'localStorage', 'getComputedStyle']) {
      Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key] });
    }
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    // jsdom has no layout. Multi-block checks below use real ProseMirror document positions.
    dom.window.Range.prototype.getClientRects = () => [];
    dom.window.Range.prototype.getBoundingClientRect = () => new dom.window.DOMRect();
    // Select the real fallback via the ComposerField boundary without breaking TipTap.
    const plugins = kind === 'plain' ? [{
      name: 'select-plain-composer',
      enforce: 'pre',
      load(id) {
        if (id.endsWith('/composer/ComposerField.tsx')) {
          return "export { ComposerPlainField as ComposerField } from './ComposerPlainField'";
        }
      },
    }] : [];
    const vite = await createServer({ root: fileURLToPath(new URL('..', import.meta.url)), configFile: false, plugins, server: { middlewareMode: true, hmr: false }, appType: 'custom', logLevel: 'silent' });
    const { act, createElement } = await import('react');
    const { createRoot } = await import('react-dom/client');
    const { Composer } = await vite.ssrLoadModule('/src/shell/Composer.tsx');
    const { observeDisplayDefaults } = await vite.ssrLoadModule('/src/shell/displayDefaults.ts');
    const container = document.getElementById('root');
    const root = createRoot(container);
    const props = {
      noHost: false, modelLabel: 'fixture', modelChoicePending: true, effortLevel: null,
      effortSource: 'fallback', effortOverride: '', accessTier: null,
    };
    const multiline = 'first line\n\nlast line';
    const sent = [];
    const editor = () => container.querySelector(`[data-composer-field="${kind}"]`);
    async function mount(key, defaultValue = '', accept = true) {
      await act(async () => root.render(createElement(Composer, {
        ...props, key, defaultValue, onSend: (text) => { if (accept) sent.push(text); return accept; },
      })));
      assert.ok(editor(), `${kind} field mounted`);
    }
    const shown = () => kind === 'plain' ? editor().value : editor().textContent;
    async function key(key, modifiers = {}) {
      const event = new dom.window.KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...modifiers });
      await act(async () => { editor().dispatchEvent(event); });
      return event.defaultPrevented;
    }

    try {
      localStorage.setItem(storageKey, JSON.stringify(['old', '/compact']));
      await mount('empty');
      assert.equal(await key('ArrowUp', { shiftKey: true }), false);
      assert.equal(await key('ArrowUp', { isComposing: true }), false);
      assert.equal(await key('ArrowUp'), true);
      assert.equal(shown(), '/compact');
      assert.notEqual(editor().getAttribute('role'), 'combobox', 'recall keeps the slash menu closed');
      assert.equal(await key('ArrowUp'), true);
      assert.equal(shown(), 'old');
      assert.equal(await key('ArrowDown'), true);
      assert.equal(shown(), '/compact');
      assert.equal(await key('ArrowDown'), true);
      assert.equal(shown(), '');

      await mount('slash-typed', '/');
      assert.equal(editor().getAttribute('role'), 'combobox', 'typing still opens the slash menu');
      assert.equal(await key('ArrowDown'), true);
      assert.equal(shown(), '/');

      await mount('draft', 'unsent draft', false);
      await key('ArrowUp');
      assert.equal(shown(), 'unsent draft');
      await key('Enter');
      assert.deepEqual(JSON.parse(localStorage.getItem(storageKey)), ['old', '/compact']);
      assert.equal(shown(), 'unsent draft');

      await mount('send', 'new send');
      await key('Enter');
      assert.deepEqual(sent, ['new send']);
      assert.deepEqual(JSON.parse(localStorage.getItem(storageKey)), ['old', '/compact', 'new send']);
      assert.equal(shown(), '');

      localStorage.setItem(storageKey, JSON.stringify(['old', multiline]));
      assert.equal(await key('ArrowUp'), true);
      if (kind === 'plain') {
        editor().setSelectionRange(multiline.length, multiline.length);
        assert.equal(await key('ArrowUp'), false, 'last line leaves Up to the textarea');
        editor().setSelectionRange(0, 2);
        assert.equal(await key('ArrowUp'), false, 'a selection leaves Up to the textarea');
        editor().setSelectionRange(0, 0);
      } else {
        const pm = editor().editor;
        const end = pm.state.doc.content.size - 1;
        await act(async () => pm.commands.setTextSelection(end));
        // ProseMirror may handle the native movement itself. The recall must stay the same.
        await key('ArrowUp');
        assert.equal(shown(), 'first linelast line');
        await act(async () => pm.commands.setTextSelection({ from: 1, to: 3 }));
        await key('ArrowUp');
        assert.equal(shown(), 'first linelast line');
        await act(async () => pm.commands.setTextSelection(1));
      }
      assert.equal(await key('ArrowUp'), true);
      assert.equal(shown(), 'old');

      await act(async () => observeDisplayDefaults({ revision: 1, general: { composer_history_entries: 1 } }));
      await mount('limited', 'kept');
      await key('Enter');
      assert.deepEqual(JSON.parse(localStorage.getItem(storageKey)), ['kept']);
    } finally {
      await act(async () => root.unmount());
      await vite.close();
      dom.window.close();
    }
  });
}
