// The application's own token entry point and component stylesheets, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import { StrictMode, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { createRoot } from 'react-dom/client';
import type { CompatHostKind } from '../../../src/bridge/compatConnect';
import { CompatHostForm } from '../../../src/admin/CompatHostForm';
import { useCompatConnect, type CompatFormValues } from '../../../src/admin/useCompatConnect';
import { ProviderAccountsPanel } from '../../../src/admin/ProviderAccountsPanel';
import type { ProviderTopologyObservation } from '../../../src/admin/providerTopologyObservation';
import { fakeHost, topologyStore, topologyWith, type TopologyStore } from './fakeHost';
import './compat-form-fixture.css';

/** One thing the person does to the form: pick a host, type into a field, or paste a key. */
type Step = { readonly preset: CompatHostKind } | { readonly patch: Partial<CompatFormValues> } | { readonly key: string };

/**
 * The real add form, driven by the real hook over the fake host, after the given steps. Each step is applied
 * on its own render, as typing would, so the price follows the URL exactly as it does in Admin.
 */
function ScriptedForm({ title, steps }: { readonly title: string; readonly steps: readonly Step[] }) {
  const client = useMemo(() => fakeHost(), []);
  const compat = useCompatConnect(client, async () => undefined);
  const [done, setDone] = useState(0);
  useEffect(() => {
    if (compat.presets === null || done >= steps.length) return;
    const step = steps[done];
    if ('preset' in step) compat.choosePreset(step.preset);
    else if ('patch' in step) compat.change(step.patch);
    else compat.setKey(step.key);
    setDone(done + 1);
  }, [compat, done, steps]);
  return <section className="compatFixture__case" aria-label={title}>
    <h2>{title}</h2>
    <div className="providerAccounts"><CompatHostForm compat={compat} onDone={() => undefined} /></div>
  </section>;
}

/** The real Providers panel over a fake topology that the fake host's Set price changes. */
function AccountPanel({ title, store, open, onSent }: { readonly title: string; readonly store: TopologyStore; readonly open: boolean; readonly onSent: (line: string) => void }) {
  const client = useMemo(() => fakeHost(store, onSent), [store, onSent]);
  const view = useSyncExternalStore(store.subscribe, store.get);
  const observation: ProviderTopologyObservation = { view, busy: false, error: null, stale: false, observedAt: new Date().toISOString(),
    refresh: async () => store.get() };
  const area = useRef<HTMLElement>(null);
  useEffect(() => { if (open) area.current?.querySelectorAll<HTMLDetailsElement>('li.providerAccounts__account > details').forEach((row) => { row.open = true; }); }, [open]);
  return <section ref={area} className="compatFixture__case compatFixture__case--wide" aria-label={title}>
    <h2>{title}</h2>
    <ProviderAccountsPanel client={client} observation={observation} />
  </section>;
}

const LOCAL: readonly Step[] = [{ preset: 'custom' }, { patch: { displayName: 'LM Studio' } }, { patch: { baseURL: 'http://localhost:1234/v1' } }, { key: 'fixture-key' }];
const REMOTE_EMPTY: readonly Step[] = [...LOCAL.slice(0, 3), { patch: { displayName: 'Example host' } }, { patch: { baseURL: 'https://llm.example.com/v1' } }, { key: 'fixture-key' }];
const REMOTE_ZERO: readonly Step[] = [{ preset: 'custom' }, { patch: { displayName: 'Example host' } }, { patch: { baseURL: 'https://llm.example.com/v1' } },
  { patch: { inputPrice: '0' } }, { patch: { outputPrice: '0' } }, { key: 'fixture-key' }];

function Fixture() {
  const [log, setLog] = useState<readonly string[]>([]);
  const onSent = useMemo(() => (line: string) => setLog((lines) => [line, ...lines].slice(0, 8)), []);
  const before = useMemo(() => topologyStore(topologyWith({ price_source: 'unpriced' })), []);
  const after = useMemo(() => topologyStore(topologyWith({ price_source: 'operator', operator_input_per_million: '0', operator_output_per_million: '0' }, 8)), []);
  return <main className="compatFixture">
    <header className="compatFixture__bar">
      <strong>OpenAI-compatible host price</strong>
      <span>Real components over a fake host. Nothing here contacts a host.</span>
    </header>
    <ol className="compatFixture__log" aria-label="Requests the fake host received">{log.map((line, index) => <li key={`${index}:${line}`}>{line}</li>)}</ol>
    <div className="compatFixture__grid">
      <ScriptedForm title="1. Host on this computer: No price is offered and chosen" steps={LOCAL} />
      <ScriptedForm title="2. Host elsewhere, URL moved off this computer: a typed price, still empty" steps={REMOTE_EMPTY} />
      <ScriptedForm title="3. Host elsewhere with 0 and 0 typed: Connect is available" steps={REMOTE_ZERO} />
    </div>
    <AccountPanel title="4. Admin: an account saved elsewhere with no price (press Set price on the row)" store={before} open={false} onSent={onSent} />
    <AccountPanel title="5. Admin: the same account after Set price with 0 and 0" store={after} open onSent={onSent} />
  </main>;
}

const root = document.getElementById('root');
if (root === null) throw new Error('The fixture root element is missing.');
createRoot(root).render(<StrictMode><Fixture /></StrictMode>);
