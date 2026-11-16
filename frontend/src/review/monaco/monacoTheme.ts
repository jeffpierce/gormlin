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

/** Compose an overlay opacity with the token's existing alpha without producing invalid ten-digit hex. */
function withOpacity(token: string, opacity: number): string {
  const color = hex(token);
  const alpha = Math.round(parseInt(color.slice(7, 9), 16) * opacity).toString(16).padStart(2, '0');
  return `${color.slice(0, 7)}${alpha}`;
}

/** Forced-colours windows (Windows High Contrast) get Monaco's high-contrast theme; the review palette cannot survive them. */
const forcedColors = (): boolean => window.matchMedia('(forced-colors: active)').matches;
/** The theme name the diff editor is created with. */
export const reviewThemeName = (): string => (forcedColors() ? 'hc-black' : REVIEW_THEME);

/** Define the review theme from the app's current tokens and select it. */
export function applyReviewTheme(monaco: typeof Monaco): void {
  if (forcedColors()) { monaco.editor.setTheme('hc-black'); return; }
  monaco.editor.defineTheme(REVIEW_THEME, {
    // Review surfaces and tokens are dark-only until the light palette is approved.
    base: 'vs-dark', inherit: true, rules: [],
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
      'diffEditor.insertedTextBackground': withOpacity('--color-review-add-edge', 0x55 / 0xff),
      'diffEditor.removedLineBackground': hex('--color-review-remove-background'),
      'diffEditor.removedTextBackground': withOpacity('--color-review-remove-edge', 0x55 / 0xff),
      'diffEditor.border': hex('--color-border-default'),
    },
  });
  monaco.editor.setTheme(REVIEW_THEME);
}
