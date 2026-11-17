/** Host state the chat column does not draw, by diagnostic event name; an empty value means the state is clear. */
export type ChatStateCauses = Readonly<Record<string, string | null | undefined | false>>;

/** The events whose cause appeared or changed since the last call; `last` is updated in place,
 * so one cause is written once however often the chat renders, and again only after it clears or changes. */
export function newChatStateReports(last: Map<string, string>, causes: ChatStateCauses): Array<{ event: string; cause: string }> {
  const fresh: Array<{ event: string; cause: string }> = [];
  for (const [event, value] of Object.entries(causes)) {
    const cause = value || '';
    if ((last.get(event) ?? '') === cause) continue;
    last.set(event, cause);
    if (cause) fresh.push({ event, cause });
  }
  return fresh;
}
