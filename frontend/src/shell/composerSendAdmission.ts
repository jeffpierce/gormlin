import type { ComposerProps } from './composerInterface';

/** Invoke the real admission handler and report whether Composer may clear its local draft. */
export function dispatchComposerSend(onSend: ComposerProps['onSend'], text: string, interrupt: boolean): boolean {
  const admission = onSend(text, interrupt);
  return admission !== null && admission !== false;
}
