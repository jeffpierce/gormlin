import type { ReactElement } from 'react';
import { failureCode, failureSentence } from './failureSentence';

/** A host message shown to the operator: "ERR-CODE: sentence" renders as the sentence, with the code kept in the
 * element's title (technical detail); a message without a code renders as itself. The one place that splits a
 * coded message for display, so no screen shows a raw code as its first words. */
export function CodedMessage({ text }: { readonly text: string }): ReactElement {
  const code = failureCode(text);
  return <span title={code}>{failureSentence(text)}</span>;
}
