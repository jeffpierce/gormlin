import { SchemaBrowserExtensions } from '../bridge/generated/browserExtensions.gen';
import type { BrowserExtension, BrowserExtensionsAction, BrowserExtensionsDoneReply, BrowserExtensionsEvent, BrowserExtensionsListReply } from '../bridge/generated/browserExtensions.gen';

export { SchemaBrowserExtensions };
export type { BrowserExtension, BrowserExtensionsAction };

/** What any one extensions reply carries; which fields are present depends on the action. */
export type ExtensionsReply = Partial<BrowserExtensionsListReply> & BrowserExtensionsDoneReply;

// Chrome's profile is the one record of installed extensions and every list
// arrives from Gormlin's own host, typed by the generated wire layer
// (go run ./tools/wiregen). The host rejects a malformed request.
export const extensionsFromEvent = (payload: unknown): readonly BrowserExtension[] => (payload as BrowserExtensionsEvent).extensions;
export const extensionsReplyOf = (payload: unknown, expected: BrowserExtensionsAction): ExtensionsReply => {
  const reply = payload as ExtensionsReply;
  if (reply.action !== expected) throw new Error(`The host answered ${expected} with ${String(reply.action)}.`);
  return reply;
};
