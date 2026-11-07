import { useEffect, useRef, useState } from 'react';
import { adminErrorText } from '../../admin/adminErrorText';
import type { ReviewDiffLine } from '../../bridge/generated/review.gen';
import { diffSides, languageFor } from './reviewDiffText';

const MAX_HEIGHT = 520, MIN_HEIGHT = 40;

/** Read-only Monaco diff of one retained file: original against proposed. */
export function MonacoDiff({ path, lines, label }: { readonly path: string; readonly lines: readonly ReviewDiffLine[]; readonly label: string }) {
  const host = useRef<HTMLDivElement>(null);
  const [height, setHeight] = useState(MIN_HEIGHT);
  const [failure, setFailure] = useState('');
  useEffect(() => {
    const element = host.current;
    if (!element) return;
    let cancelled = false, dispose = () => {};
    setFailure('');
    Promise.all([import('./monacoSetup'), import('./monacoTheme')]).then(([{ monaco }, { applyReviewTheme, REVIEW_THEME }]) => {
      if (cancelled) return;
      const sides = diffSides(lines);
      const language = languageFor(path, monaco.languages.getLanguages());
      applyReviewTheme(monaco);
      const editor = monaco.editor.createDiffEditor(element, {
        readOnly: true, originalEditable: false, accessibilitySupport: 'on', ariaLabel: label, tabFocusMode: true,
        automaticLayout: true, renderSideBySide: true, useInlineViewWhenSpaceIsLimited: true, renderSideBySideInlineBreakpoint: 900,
        enableSplitViewResizing: false, renderOverviewRuler: false, hideUnchangedRegions: { enabled: false },
        minimap: { enabled: false }, scrollBeyondLastLine: false, fontSize: 12.5, lineHeight: 19, folding: false, contextmenu: false,
        scrollbar: { alwaysConsumeMouseWheel: false }, theme: REVIEW_THEME,
      });
      const original = monaco.editor.createModel(sides.original, language), modified = monaco.editor.createModel(sides.modified, language);
      editor.setModel({ original, modified });
      const numbered = (numbers: readonly (number | undefined)[]) => ({ lineNumbers: (n: number) => String(numbers[n - 1] ?? '') });
      editor.getOriginalEditor().updateOptions(numbered(sides.originalNumbers));
      editor.getModifiedEditor().updateOptions(numbered(sides.modifiedNumbers));
      const fit = () => setHeight(Math.min(MAX_HEIGHT, Math.max(MIN_HEIGHT, editor.getOriginalEditor().getContentHeight(), editor.getModifiedEditor().getContentHeight())));
      const listeners = [editor.getOriginalEditor().onDidContentSizeChange(fit), editor.getModifiedEditor().onDidContentSizeChange(fit), editor.onDidUpdateDiff(fit)];
      fit();
      const themeWatch = new MutationObserver(() => applyReviewTheme(monaco));
      themeWatch.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
      dispose = () => { themeWatch.disconnect(); listeners.forEach((l) => l.dispose()); editor.dispose(); original.dispose(); modified.dispose(); };
    }).catch((error: unknown) => {
      console.error('monaco review diff failed to load', { path, error, effect: 'diff view unavailable' });
      if (!cancelled) setFailure(`The diff viewer failed to load: ${adminErrorText(error, 'unknown error')}`);
    });
    return () => { cancelled = true; dispose(); };
  }, [path, lines, label]);
  return failure ? <p className="reviewFile__note" role="alert">{failure}</p> : <div ref={host} className="reviewFile__monaco" style={{ height }} />;
}
