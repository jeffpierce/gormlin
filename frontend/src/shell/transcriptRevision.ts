const revisions = new WeakMap<object, number>();
let nextRevision = 0;

/** Revision an immutable transcript snapshot without reading any message body. */
export function transcriptRevision(messages: readonly { readonly id: string }[]): string {
  let revision = revisions.get(messages);
  if (revision === undefined) {
    revision = ++nextRevision;
    revisions.set(messages, revision);
  }
  return String(revision);
}
