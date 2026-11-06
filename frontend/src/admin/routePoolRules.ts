/** How a pool member is picked, as documented in internal/routing/README.md. Keep the two in step. */
export const routePoolRules: readonly string[] = [
  'Each member has a level: 0 implement, 1 reconcile, 2 join or 3 plan.',
  "For each message, Gormlin asks the local decision model (Tev1; the Auto row names its exact tag) on this machine's Ollama three questions: does the message ask for any work, which of the four levels it needs, and how much care (effort) it needs. A message that does not ask for work (below 0.5) is level 0; otherwise the most likely level wins. It reads the message text (at most 1 KB: the start and the end of a longer message) and attachment names, never their content.",
  'There are no other rules and no fallback: if Ollama or the model is missing, the send is refused with the reason.',
  'The first member at the decided level wins. With no member at that level, the member at the nearest level is used (the lower one on a tie).',
  'If a message has images, members whose model is observed not to accept images are skipped first.',
  'Effort "auto" is judged per message by the same decision model, apart from the level: low, medium, high or xhigh, clamped to what the model accepts. An explicit chat effort still wins.',
  'If the chosen member cannot run (signed out, rate limited, refused), the turn fails and names the member. Only with "on failure, try the next member" does the next one run, and every use is reported in the chat and the log.',
];
