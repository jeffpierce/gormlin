import { isValidElement, useEffect, useRef, useState, type ReactNode } from 'react';
import { clipboardCause, clipboardFailureNotice, writeShellClipboard } from './ShellClipboardEffect';
import './TranscriptCodeBlock.css';

/*
 * A fenced code block with its language label and a visible Copy button (the
 * right-click Copy code block item stays). The outcome is announced through a
 * polite status region; a clipboard refusal is shown as the typed failure and
 * stays until the next attempt.
 */

function languageOf(children: ReactNode): string | undefined {
  if (!isValidElement<{ className?: string }>(children)) return undefined;
  return /(?:^|\s)language-([\w+#.-]+)/.exec(children.props.className ?? '')?.[1];
}

type CopyState = { readonly kind: 'idle' } | { readonly kind: 'copied' } | { readonly kind: 'failed'; readonly notice: string };

export function TranscriptCodeBlock({ children }: { readonly children: ReactNode }) {
  const pre = useRef<HTMLPreElement>(null);
  const [state, setState] = useState<CopyState>({ kind: 'idle' });
  useEffect(() => {
    if (state.kind !== 'copied') return undefined;
    const timer = setTimeout(() => setState({ kind: 'idle' }), 2_000);
    return () => clearTimeout(timer);
  }, [state]);
  const copy = async () => {
    try {
      await writeShellClipboard({ request_id: crypto.randomUUID(), action: 'copy_text', text: pre.current?.innerText ?? '' });
      setState({ kind: 'copied' });
    } catch (error) {
      setState({ kind: 'failed', notice: clipboardFailureNotice('copy_text', clipboardCause(error)) });
    }
  };
  const language = languageOf(children);
  return <div className="gormlinCodeBlock">
    <div className="gormlinCodeBlock__header">
      <span className="gormlinCodeBlock__language">{language ?? 'code'}</span>
      <span className="gormlinCodeBlock__status" role="status">{state.kind === 'copied' ? 'Copied' : state.kind === 'failed' ? state.notice : ''}</span>
      <button type="button" className="gormlinCodeBlock__copy gormlin-focus-ring" onClick={() => { void copy(); }}
        aria-label={`Copy ${language ?? 'code'} code block`}>Copy</button>
    </div>
    <pre ref={pre} className="gormlinTranscriptMarkdown__pre" tabIndex={0} aria-label="Code block" data-context-menu-code="">{children}</pre>
  </div>;
}
