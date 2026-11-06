/** How a pool member is picked, as documented in internal/routing/README.md. Keep the two in step. */
export const routePoolRules: readonly string[] = [
  'Each member has a role: efficient (the default) or capable.',
  "For each message, Gormlin asks the decision model tev1:0.8b on this machine's Ollama whether a fast low-cost model fully handles it (efficient) or it needs the strongest model (capable). It reads the message text (at most 1 KB) and attachment names, never their content.",
  'Capable when the model gives p(capable) of 0.5 or more; otherwise efficient. There are no other rules and no fallback: if Ollama or the model is missing, the send is refused with the reason.',
  'Among members of the decided role, the first in this list wins. With no member of that role, the first member is used.',
  'If a message has images, members whose model is observed not to accept images are skipped first.',
  'Effort "auto" is low for efficient and high for capable, clamped to what the model accepts. An explicit chat effort still wins.',
  'If the chosen member cannot run (signed out, rate limited, refused), the turn fails and names the member. Only with "on failure, try the next member" does the next one run, and every use is reported in the chat and the log.',
];
