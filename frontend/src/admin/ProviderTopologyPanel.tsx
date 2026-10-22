import type {
  ProviderTopologyBinding, ProviderTopologyPayload, ProviderTopologyRuntimeBinding,
  ProviderBindingStatus,
} from '../bridge/providerAdminWire';
import type { ProviderTopologyObservation } from './providerTopologyObservation';
import { stateFor } from '../state-vocab';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import './providerTopology.css';

const stateForRuntime = (state: ProviderTopologyPayload['runtime_state']) => {
  if (state === 'active') return stateFor('healthy');
  if (state === 'held') return stateFor('holding');
  if (state === 'revision_mismatch') return stateFor('stale');
  if (state === 'closed' || state === 'unavailable') return stateFor('unavailable');
  return stateFor('unknown');
};
const bindingState = (binding: ProviderTopologyBinding) =>
  binding.status === 'activated' ? stateFor('healthy') : binding.status === 'held' ? stateFor('holding') : stateFor('unknown');
const bindingCounts = (bindings: readonly ProviderTopologyBinding[]) => ({
  configured: bindings.length,
  activated: bindings.filter((item) => item.status === 'activated').length,
  held: bindings.filter((item) => item.status === 'held').length,
});
const identity = (parts: readonly [string, string][]) => parts.filter(([, value]) => value !== '').map(([label, value]) => `${label}: ${value}`).join(' · ');

export interface ProviderTopologyPanelProps { readonly observation: ProviderTopologyObservation }

export function ProviderTopologyPanel({ observation }: ProviderTopologyPanelProps) {
  const { view, busy, error, stale, observedAt, refresh } = observation;
  const observedText = observedAt === null ? null : new Date(observedAt).toLocaleString();

  const counts = view ? bindingCounts(view.bindings) : null;
  return <section className="providerTopology" aria-label="Provider topology administration">
    <header className="providerTopology__header">
      <div><h2>Provider topology</h2><p>Read-only view of configured accounts, routes, credentials, and observed runtime bindings.</p></div>
      <button type="button" onClick={() => { void refresh().catch(() => undefined); }} disabled={busy}>{busy ? 'Reading…' : 'Refresh'}</button>
    </header>
    {error && <div className="providerTopology__error" role="alert">{error}{view ? ' The snapshot below is historical, not live.' : ' No provider topology snapshot is available.'}</div>}
    {view && <div className="providerTopology__status" role="status">{stale ? 'Historical snapshot · current topology is not verified.' : `Observed ${observedText ?? 'at an unknown time'} at configuration revision ${view.config_revision}.`}</div>}
    {!view ? <p className="providerTopology__muted">{busy ? 'Reading provider topology…' : 'No provider topology observation yet.'}</p> : <>
      <div className="providerTopology__state">
        <StatusIndicator state={stale ? stateFor('stale') : stateForRuntime(view.runtime_state)} />
        <span><strong>{stale ? 'historical snapshot' : view.runtime_state.replace('_', ' ')}</strong> · configuration {view.config_revision} · runtime {view.runtime_revision}</span>
      </div>
      <p className="providerTopology__unknown"><strong>Capability unknown:</strong> this observation contains no provider probe, authentication, billing, quota, or readiness evidence.</p>
      {counts && <dl className="providerTopology__counts"><div><dt>Configured</dt><dd>{counts.configured}</dd></div><div><dt>Activated</dt><dd>{counts.activated}</dd></div><div><dt>Held</dt><dd>{counts.held}</dd></div></dl>}
      <TopologySection title="Configured graph" count={view.bindings.length}>
        <div className="providerTopology__rows">{view.bindings.map((binding) => <BindingRow key={binding.model_binding_id} binding={binding} />)}</div>
      </TopologySection>
      <TopologySection title="Runtime bindings" count={view.runtime_bindings.length}>
        <div className="providerTopology__rows">{view.runtime_bindings.map((binding) => <RuntimeRow key={binding.model_binding_id} binding={binding} runtimeState={view.runtime_state} bindingStatus={view.bindings.find((configured) => configured.model_binding_id === binding.model_binding_id)?.status} />)}</div>
      </TopologySection>
      <TopologySection title="Provider resources" count={view.resources.length}>
        <div className="providerTopology__rows">{view.resources.map((resource) => <div className="providerTopology__row" key={`${resource.route_instance_id}:${resource.generation}`}><StatusIndicator state={resource.retirement_failed ? stateFor('failed') : resource.active ? stateFor('healthy') : stateFor('unknown')} /><span>{resource.status} · generation {resource.generation}</span><small>{resource.lease_count} leases · {resource.candidate_pins} candidate pins</small><details><summary>Identity</summary><code>{identity([['route', resource.route_instance_id]])}</code></details></div>)}</div>
      </TopologySection>
      <TopologySection title="Holds" count={view.holds.length}>
        {view.holds.length === 0 ? <p className="providerTopology__muted">No bounded holds were reported.</p> : <div className="providerTopology__rows">{view.holds.map((hold, index) => <div className="providerTopology__row" key={`${hold.target_id}:${index}`}><StatusIndicator state={stateFor('holding')} /><span>{hold.cause}</span><details><summary>Identity</summary><code>{hold.target_id}</code></details></div>)}</div>}
      </TopologySection>
      <TopologySection title="Configured identities" count={view.vendors.length + view.accounts.length + view.billing_lanes.length + view.routes.length + view.credentials.length}>
        <p className="providerTopology__muted">Labels and enabled state are shown here; opaque identities stay behind each detail disclosure.</p>
        <div className="providerTopology__identityGrid">{view.vendors.map((item) => <IdentityRow key={item.vendor_id} label={`Vendor · ${item.label}`} enabled={item.enabled} id={item.vendor_id} detail={item.enabled ? 'Configured vendor' : 'Disabled vendor'} />)}{view.accounts.map((item) => <IdentityRow key={item.account_id} label={`Account · ${item.label}`} enabled={item.enabled} id={item.account_id} detail={`vendor: ${item.vendor_id} · purpose: ${item.purpose}`} />)}{view.billing_lanes.map((item) => <IdentityRow key={item.billing_lane_id} label={`Billing lane · ${item.label}`} id={item.billing_lane_id} detail={`intended class: ${item.intended_class}`} />)}{view.routes.map((item) => <IdentityRow key={item.route_instance_id} label={`Route · ${item.label}`} enabled={item.enabled} id={item.route_instance_id} detail={`account: ${item.account_id} · type: ${item.route_type_id} · credential: ${item.credential_reference_id} · generation: ${item.generation}`} />)}{view.credentials.map((item) => <IdentityRow key={item.credential_reference_id} label="Credential metadata" enabled={item.enabled} id={item.credential_reference_id} detail={`account: ${item.account_id} · source: ${item.source_id}`} />)}</div>
      </TopologySection>
    </>}
  </section>;
}

function TopologySection({ title, count, children }: { readonly title: string; readonly count: number; readonly children: React.ReactNode }) {
  return <section className="providerTopology__section"><h3>{title} <span>({count})</span></h3>{children}</section>;
}
function BindingRow({ binding }: { readonly binding: ProviderTopologyBinding }) {
  return <div className="providerTopology__row"><StatusIndicator state={bindingState(binding)} /><span>{binding.label} · {binding.vendor_model_id} · {binding.execution_mode}</span><small>{binding.status}{binding.hold_cause ? ` · ${binding.hold_cause}` : ''}</small><details><summary>Identity and observation</summary><code>{operatorIdentity([['model binding', binding.model_binding_id], ['account', binding.account_id], ['route', binding.route_instance_id], ['route type', binding.route_type_id], ['route generation', binding.route_generation], ['vendor model', binding.vendor_model_id], ['execution mode', binding.execution_mode], ['billing lane', binding.billing_lane_id], ['credential', binding.credential_reference_id], ['credential generation', binding.credential_generation], ['source revision', binding.source_revision], ['reference revision', binding.reference_revision], ['grant revision', binding.grant_revision], ['resolver revision', binding.resolver_revision], ['pin', binding.pin_id], ['pin revision', binding.pin_revision], ['subject namespace', binding.subject_namespace], ['enabled', binding.enabled]])}</code></details></div>;
}
function RuntimeRow({ binding, runtimeState, bindingStatus }: { readonly binding: ProviderTopologyRuntimeBinding; readonly runtimeState: ProviderTopologyPayload['runtime_state']; readonly bindingStatus?: ProviderBindingStatus }) {
  const state = bindingStatus === 'held' ? stateFor('holding') : bindingStatus !== 'activated' ? stateFor('unknown') : stateForRuntime(runtimeState);
  return <div className="providerTopology__row"><StatusIndicator state={state} /><span>{binding.vendor_model_id} · {binding.execution_mode}</span><small>route generation {binding.route_generation} · credential generation {binding.credential_generation}</small><details><summary>Exact runtime identity</summary><code>{operatorIdentity([['model binding', binding.model_binding_id], ['account', binding.account_id], ['route', binding.route_instance_id], ['route type', binding.route_type_id], ['route generation', binding.route_generation], ['vendor model', binding.vendor_model_id], ['execution mode', binding.execution_mode], ['billing lane', binding.billing_lane_id], ['credential', binding.credential_reference_id], ['credential generation', binding.credential_generation], ['pin', binding.pin_id], ['pin revision', binding.pin_revision], ['auth class', binding.expected_auth_class], ['expiry', binding.credential_expires_at]])}</code></details></div>;
}
function IdentityRow({ label, enabled, id, detail }: { readonly label: string; readonly enabled?: boolean; readonly id: string; readonly detail?: string }) {
  return <div className="providerTopology__identity"><StatusIndicator state={stateFor('unknown')} /><span>{label}{enabled === undefined ? '' : ` · ${enabled ? 'Enabled' : 'Disabled'}`}</span><details><summary>Identity</summary><code>{operatorIdentity([['id', id], ['state', enabled === undefined ? undefined : enabled ? 'Enabled' : 'Disabled'], ['details', detail]])}</code></details></div>;
}

function operatorIdentity(parts: readonly [string, string | number | boolean | undefined][]) {
  return parts.map(([label, value]) => `${label}: ${value === undefined || value === '' ? 'unknown' : String(value)}`).join(' · ');
}

export default ProviderTopologyPanel;
