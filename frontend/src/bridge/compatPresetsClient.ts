import { CompatPresetsSchema } from './generated/providers.gen';
import type { CompatPresetsReply } from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';

export interface CompatPresetsClient {
  /** The host's own table of OpenAI-compatible host presets; the page keeps no copy. */
  readonly readCompatPresets: () => Promise<CompatPresetsReply>;
}

export function compatPresetsRequests(request: ClientRequest): CompatPresetsClient {
  return {
    async readCompatPresets() {
      return (await request('query', CompatPresetsSchema, {}, [CompatPresetsSchema], 15_000)) as CompatPresetsReply;
    },
  };
}
