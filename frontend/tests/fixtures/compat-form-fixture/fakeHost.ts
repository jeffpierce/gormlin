// A fake host for the OpenAI-compatible price fixture: the presets the bridge sends, one saved account, and
// the account update the Set price control sends. Everything the real components ask the host for that this
// fixture does not cover is refused with a plain sentence instead of being invented.
import type { HostClient } from '../../../src/bridge/client';
import type { CompatPreset, CompatRouteView, ProviderAccountUpdateReply, ProviderTopology } from '../../../src/bridge/generated/providers.gen';

/** The presets as compatdialect.FormPresets and the bridge send them. */
export const PRESETS: readonly CompatPreset[] = [
  { kind: 'openrouter', label: 'OpenRouter', base_url: 'https://openrouter.ai/api/v1', price_source: 'listing', reads_price_list: true },
  { kind: 'fireworks', label: 'Fireworks', base_url: 'https://api.fireworks.ai/inference/v1', price_source: 'operator', reads_price_list: false },
  { kind: 'custom', label: 'Custom host', base_url: '', price_source: 'operator', reads_price_list: false },
];

const REFUSED = 'A host that is not on this computer needs a price. Enter one, or 0 if it is free.';
const ACCOUNT = 'acct-example', ROUTE = 'route-example', LANE = 'lane-example', CREDENTIAL = 'cred-example';

/** One account saved at a host that is not on this computer, with the price given. */
export function topologyWith(price: Pick<CompatRouteView, 'price_source' | 'operator_input_per_million' | 'operator_output_per_million'>, revision = 7): ProviderTopology {
  const compat: CompatRouteView = { display_name: 'Example host', host_kind: 'custom', base_url: 'https://llm.example.com/v1',
    on_this_computer: false, reads_price_list: false, dialect: [], ...price };
  return {
    schema_version: 'fixture', config_revision: revision, runtime_revision: revision, runtime_state: 'active',
    vendors: [{ vendor_id: 'VENDOR-OPENAI-COMPAT', label: 'OpenAI-compatible host', enabled: true }],
    accounts: [{ account_id: ACCOUNT, vendor_id: 'VENDOR-OPENAI-COMPAT', label: 'Example host · API key', purpose: 'api', enabled: true }],
    billing_lanes: [{ billing_lane_id: LANE, label: 'Example host — metered API', intended_class: 'metered-api' }],
    credentials: [{ credential_reference_id: CREDENTIAL, account_id: ACCOUNT, source_id: 'source-example', enabled: true, source_class: 'pasted_key' }],
    routes: [{ route_instance_id: ROUTE, account_id: ACCOUNT, route_type_id: 'RT-OPENAI-COMPAT-HTTP', credential_reference_id: CREDENTIAL,
      billing_lane_id: LANE, execution_modes: ['ordinary'], label: 'Example host API', enabled: true, generation: revision,
      availability: 'active', readiness: 'ready', evidence: { credential: 'resolved' }, compat }],
    bindings: [], runtime_bindings: [],
    resources: [{ route_instance_id: ROUTE, generation: revision, credential_generation: 1, status: 'active', active: true, candidate_pins: 0, lease_count: 0, retirement_failed: false }],
    holds: [],
  } as unknown as ProviderTopology;
}

/** A small observable topology: what the fake host holds, and who re-reads it on change. */
export function topologyStore(initial: ProviderTopology) {
  let view = initial;
  const listeners = new Set<() => void>();
  return {
    get: () => view,
    set: (next: ProviderTopology) => { view = next; listeners.forEach((listener) => listener()); },
    subscribe: (listener: () => void) => { listeners.add(listener); return () => { listeners.delete(listener); }; },
  };
}
export type TopologyStore = ReturnType<typeof topologyStore>;

/** The fake host. `sent` hears every account update exactly as the page sent it. */
export function fakeHost(store?: TopologyStore, sent?: (line: string) => void): HostClient {
  const known: Record<string, (...args: never[]) => Promise<unknown>> = {
    readCompatPresets: async () => ({ schema_version: 'gormlin.compat-presets.v1', presets: PRESETS }),
    uiEvent: async () => ({}),
    connectOnboardingAPIKey: async () => { throw new Error('Connecting is not part of this fixture.'); },
    readConfig: async () => ({ revision: store?.get().config_revision ?? 1, accounts: [{ account_id: ACCOUNT, vendor_id: 'VENDOR-OPENAI-COMPAT',
      label: 'Example host · API key', shortname: 'Example host', shortname_explicit: false, enabled: true, full_input_window: false, image_generation: false }] }),
    listSourceModels: async () => {
      const view = store?.get();
      const route = view?.routes[0];
      return { schema_version: 'fixture', command_id: 'fixture', source_id: 'fixture', account_id: ACCOUNT, route_type_id: 'RT-OPENAI-COMPAT-HTTP',
        route_instance_id: ROUTE, route_generation: route?.generation, config_revision: view?.config_revision, credential_reference_id: CREDENTIAL,
        credential_generation: 1, observed_at: new Date().toISOString(), inventory_observed: true, models: [{ id: 'example/model-large' }, { id: 'example/model-small' }] };
    },
    updateProviderAccount: (async (input: { accountID: string; action: string; price?: { source: string; input?: string; output?: string } }) => {
      const price = input.price;
      sent?.(`account update: action=${input.action} price_source=${price?.source ?? '-'} input=${price?.input || '-'} output=${price?.output || '-'}`);
      if (input.action !== 'set_price' || !store || !price) throw new Error('This change is not part of this fixture.');
      const route = store.get().routes[0];
      if (price.source === 'unpriced' && !route.compat?.on_this_computer) throw Object.assign(new Error(REFUSED), { code: 'ERR-PROTOCOL-UNQUALIFIED' });
      const next = topologyWith(price.source === 'operator'
        ? { price_source: 'operator', operator_input_per_million: price.input, operator_output_per_million: price.output }
        : { price_source: price.source as CompatRouteView['price_source'] }, store.get().config_revision + 1);
      store.set(next);
      return { schema_version: 'gormlin.provider.account.update.v1', command_id: 'fixture', account_id: ACCOUNT, action: 'set_price',
        receipt_id: 'fixture', resulting_revision: next.config_revision, notices: [], route_notices: [], topology: next } as unknown as ProviderAccountUpdateReply;
    }) as never,
  };
  return new Proxy(known, {
    get: (target, name: string) => target[name] ?? (async () => { throw new Error(`${name} is not part of this fixture.`); }),
  }) as unknown as HostClient;
}
