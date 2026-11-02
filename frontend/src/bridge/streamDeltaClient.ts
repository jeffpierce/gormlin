import { SchemaStreamEvent } from './generated/streamDelta.gen';
import type { PageStreamDelta } from './generated/streamDelta.gen';

export { SchemaStreamEvent };
export type { PageStreamDelta, PageStreamEvent } from './generated/streamDelta.gen';

/**
 * The flat delta of one retained stream event. The host builds it per event type
 * (see PageStreamDelta); lifecycle events (message.started, .completed, ...) carry
 * none, which reads as an empty delta. Events come from Gormlin's own host.
 */
export function streamDeltaOf(event: { readonly delta?: unknown }): PageStreamDelta {
  return typeof event.delta === 'object' && event.delta !== null ? event.delta as PageStreamDelta : {};
}
