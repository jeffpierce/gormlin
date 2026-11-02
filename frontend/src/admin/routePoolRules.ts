/** The chooser's rules, as documented in internal/routing/README.md. Keep the two in step. */
export const routePoolRules: readonly string[] = [
  'Once per message, no extra model call. A message starting with /deep wants a deep member; /quick wants a quick one.',
  'Otherwise a message of 4000 or more characters, or any document attachment, wants a deep member.',
  'A host-driven turn (child result, job result, wake) wants a quick member.',
  'A plain message of 160 characters or fewer wants a quick member. Everything else wants a standard member.',
  'Among members of the wanted tier (untagged is standard), the first in this list wins. With no match, the first member is used.',
  'If a message has images, members whose model is observed not to accept images are skipped first.',
  'Effort "auto" is low for quick, medium for standard and high for deep, clamped to what the model accepts. An explicit chat effort still wins.',
  'If the chosen member cannot run (signed out, rate limited, refused), the turn fails and names the member. Only with "on failure, try the next member" does the next one run, and every use is reported in the chat and the log.',
];
