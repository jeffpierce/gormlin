import { memo } from 'react';

// The operator's own words, shown exactly as typed: no Markdown, so a path like
// C:\Users\me\.local-history keeps every backslash.
export const TranscriptPlainText = memo(function TranscriptPlainText({ text }: { readonly text: string }) {
  return <div className="gormlinTranscript__text gormlinTranscriptPlain">{text}</div>;
});

/** A user-lane message the operator typed: human provenance, not an accumulated or automated input. */
export function isOperatorTyped(message: { readonly role: string; readonly accumulatedInput?: boolean; readonly chronology?: { readonly provenance?: { readonly kind: string } } }): boolean {
  return message.role === 'user' && !message.accumulatedInput && (message.chronology?.provenance?.kind ?? 'human') === 'human';
}
