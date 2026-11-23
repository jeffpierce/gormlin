import { Component, type ReactNode } from 'react';
import { ComposerEditor } from './ComposerEditor';
import { ComposerPlainField } from './ComposerPlainField';
import { composerWarn } from './composerMarkdown';
import type { ComposerFieldProps } from './composerFieldTypes';

class EditorBoundary extends Component<{ readonly fallback: ReactNode; readonly children: ReactNode }, { failed: boolean }> {
  override state = { failed: false };
  static getDerivedStateFromError(): { failed: boolean } { return { failed: true }; }
  override componentDidCatch(error: unknown): void {
    // The host keeps the draft, so the plain field opens on the same text.
    composerWarn('composer.editor.init_failed', error, { fallback: 'plain_textarea' });
  }
  override render(): ReactNode { return this.state.failed ? this.props.fallback : this.props.children; }
}

/** The composer's message field. If the rich editor cannot start, a plain textarea takes its place: typing and sending still work. */
export function ComposerField(props: ComposerFieldProps) {
  return <EditorBoundary fallback={<ComposerPlainField {...props} />}><ComposerEditor {...props} /></EditorBoundary>;
}
