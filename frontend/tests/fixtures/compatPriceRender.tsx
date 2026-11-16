/*
 * Render entry for the price tests: the real add form, the real account section and the real Providers panel,
 * rendered with react-dom/server over the same pure state the hook keeps (no DOM in this runner). The form's
 * controller is built from the hook's own pure pieces (compatFormValues); the panel reads the fixture's fake
 * topology.
 */
import { renderToStaticMarkup } from 'react-dom/server';
import { CompatHostForm } from '../../src/admin/CompatHostForm';
import { CompatAccountSection } from '../../src/admin/CompatAccountSection';
import { ProviderAccountsPanel } from '../../src/admin/ProviderAccountsPanel';
import type { CompatConnectController } from '../../src/admin/useCompatConnect';
import { compatFormFromPreset, compatFormPlace, compatFormProblems, editCompatForm, type CompatFormValues } from '../../src/admin/compatFormValues';
import type { CompatHostKind } from '../../src/bridge/compatConnect';
import type { CompatPriceSource } from '../../src/bridge/generated/providers.gen';
import { fakeHost, PRESETS, topologyStore, topologyWith } from './compat-form-fixture/fakeHost';

const noop = () => undefined;

/** The add form after the given edits from a preset, with a key pasted. */
export function renderAddForm(preset: CompatHostKind, edits: readonly Partial<CompatFormValues>[]): string {
  let state = compatFormFromPreset(preset, PRESETS);
  for (const edit of edits) state = editCompatForm(state, edit, PRESETS);
  const place = compatFormPlace(state.values.kind, state.values.baseURL, PRESETS);
  const problems = compatFormProblems(state.values, place);
  const compat = { values: state.values, place, priceNote: state.priceNote, presets: PRESETS, presetFailure: null, retryPresets: noop,
    choosePreset: noop, change: noop, key: 'fixture-key', setKey: noop, problem: problems.any, formProblem: problems.form,
    canConnect: problems.any === undefined, connecting: false, connect: async () => null, cancel: async () => undefined,
    failure: null, success: null, note: null, status: 'idle' } as unknown as CompatConnectController;
  return renderToStaticMarkup(<CompatHostForm compat={compat} onDone={noop} />);
}

/** A saved account's host section with its price setting open. */
export function renderPriceSetting(source: CompatPriceSource, onThisComputer: boolean, input?: string, output?: string): string {
  const compat = { ...topologyWith({ price_source: source, operator_input_per_million: input, operator_output_per_million: output }).routes[0].compat!, on_this_computer: onThisComputer };
  return renderToStaticMarkup(<CompatAccountSection client={fakeHost()} accountID="acct-example" compat={compat} models={[]}
    onProbed={async () => undefined} priceOpen onPriceOpen={noop} />);
}

/** The Providers panel with one saved account at a host that is not on this computer. */
export function renderPanel(source: CompatPriceSource, input?: string, output?: string): string {
  const store = topologyStore(topologyWith({ price_source: source, operator_input_per_million: input, operator_output_per_million: output }));
  return renderToStaticMarkup(<ProviderAccountsPanel client={fakeHost(store)} observation={{ view: store.get(), busy: false, error: null, stale: false,
    observedAt: null, refresh: async () => store.get() }} />);
}
