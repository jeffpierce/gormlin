import type { monaco as Monaco } from './monacoSetup';

export const REVIEW_THEME = 'gormlin-review';
let canvas: CanvasRenderingContext2D | undefined;

/** Resolve a CSS color token (oklch or otherwise) to the #rrggbbaa Monaco requires. */
function hex(token: string): string {
  const probe = document.createElement('span');
  probe.style.color = `var(${token})`;
  document.body.append(probe);
  const computed = getComputedStyle(probe).color;
  probe.remove();
  if (!computed) throw new Error(`design token ${token} resolves to no color`);
  canvas ??= document.createElement('canvas').getContext('2d', { willReadFrequently: true })!;
  canvas.clearRect(0, 0, 1, 1);
  canvas.fillStyle = computed;
  canvas.fillRect(0, 0, 1, 1);
  const [r, g, b, a] = canvas.getImageData(0, 0, 1, 1).data;
  return '#' + [r, g, b, a].map((v) => v.toString(16).padStart(2, '0')).join('');
}

/** Define the review theme from the app's current tokens and select it. */
export function applyReviewTheme(monaco: typeof Monaco): void {
  const light = document.documentElement.dataset.theme === 'light';
  monaco.editor.defineTheme(REVIEW_THEME, {
    base: light ? 'vs' : 'vs-dark', inherit: true, rules: [],
    colors: {
      'editor.background': hex('--color-review-background'),
      'editor.foreground': hex('--color-text-primary'),
      'editorGutter.background': hex('--color-review-background'),
      'editorLineNumber.foreground': hex('--color-text-secondary'),
      'editorLineNumber.activeForeground': hex('--color-text-primary'),
      'editor.selectionBackground': hex('--color-review-layout-selected'),
      'editorWidget.background': hex('--color-surface-overlay'),
      'focusBorder': hex('--color-border-focus'),
      'diffEditor.insertedLineBackground': hex('--color-review-add-background'),
      'diffEditor.insertedTextBackground': hex('--color-review-add-edge') + '55',
      'diffEditor.removedLineBackground': hex('--color-review-remove-background'),
      'diffEditor.removedTextBackground': hex('--color-review-remove-edge') + '55',
      'diffEditor.border': hex('--color-border-default'),
    },
  });
  monaco.editor.setTheme(REVIEW_THEME);
}
