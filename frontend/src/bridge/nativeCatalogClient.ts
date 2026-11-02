import { SchemaNativeCatalog, SchemaNativeRefresh } from './generated/nativeCatalog.gen';
import type { NativeCatalogCommand, NativeCatalogOffer as NativeCatalogOfferWire, NativeCatalogQuery, NativeCatalogSnapshot } from './generated/nativeCatalog.gen';
import type { ConversationMutation } from './generated/conversationBranch.gen';

export type { NativeCatalogCommand, NativeCatalogQuery, NativeCatalogSnapshot, NativeCatalogRefreshState } from './generated/nativeCatalog.gen';
/** The refresh receipt is the ordinary conversation mutation receipt; native_refresh carries the refresh state. */
export type NativeCatalogMutationReply = ConversationMutation;
/** The host sends a zero snapshot when no native catalog is available; the page sees null. */
export type NativeCatalogOffer = Omit<NativeCatalogOfferWire, 'snapshot'> & { readonly snapshot: NativeCatalogSnapshot | null };

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface NativeCatalogClient {
  readonly inspectNativeCatalog: (query: NativeCatalogQuery) => Promise<NativeCatalogOffer>;
  readonly refreshNativeCatalog: (command: NativeCatalogCommand) => Promise<NativeCatalogMutationReply>;
}

const isZeroSnapshot = (snapshot: NativeCatalogSnapshot): boolean =>
  snapshot.config_revision === 0 && snapshot.binding.account_id === '' && snapshot.tools.digest === '';

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here.
export function nativeCatalogRequests(request: Request): NativeCatalogClient {
  return {
    async inspectNativeCatalog(query) {
      const offer = (await request('query', SchemaNativeCatalog, { ...query }, [SchemaNativeCatalog], 30_000)) as NativeCatalogOfferWire;
      return { ...offer, snapshot: !offer.available && isZeroSnapshot(offer.snapshot) ? null : offer.snapshot };
    },
    async refreshNativeCatalog(command) {
      return (await request('command', SchemaNativeRefresh, { ...command }, [SchemaNativeRefresh], 30_000)) as NativeCatalogMutationReply;
    },
  };
}
