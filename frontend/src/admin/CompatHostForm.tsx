import { useId } from 'react';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import type { CompatHostKind, CompatPriceSource } from '../bridge/compatConnect';
import type { CompatConnectController } from './useCompatConnect';

const PRICE_CHOICES: readonly (readonly [CompatPriceSource, string])[] = [
  ['listing', 'Use the price the host publishes'],
  ['operator', 'I type a price per million input and output tokens'],
  ['unpriced', 'No price: spending is shown as not valued'],
];

/**
 * Add an OpenAI-compatible host: preset, names, key, and price source. The key is never echoed or kept after Connect.
 * First run embeds the same form: the host is chosen in its provider list, and its footer owns Connect and Close.
 */
export function CompatHostForm({ compat, onDone, embedded = false }: { readonly compat: CompatConnectController; readonly onDone?: () => void; readonly embedded?: boolean }) {
  const id = useId();
  const { values, connecting } = compat;
  const shownProblem = values.baseURL.length > 0 || values.displayName.length > 0 ? compat.problem : undefined;
  return <form className="providerAccounts__form compatHost" aria-label="Add an OpenAI-compatible host" autoComplete="off"
    onSubmit={(event) => { event.preventDefault(); if (!embedded) void compat.connect(); }}>
    {!embedded && <h3 className="compatHost__title">Add an OpenAI-compatible host</h3>}
    {compat.presets === null && (compat.presetFailure
      ? <p className="providerAccounts__cause" role="alert"><StatusIndicator state={stateFor('failed')} />
        Host presets could not be read ({compat.presetFailure}). <button type="button" onClick={compat.retryPresets}>Try again</button></p>
      : <p className="providerAccounts__meta" role="status"><StatusIndicator state={stateFor('loading')} />Reading host presets</p>)}
    <div className="providerAccounts__fields">
      {!embedded && <div className="providerAccounts__field">
        <label htmlFor={`${id}-preset`}>Host</label>
        <select id={`${id}-preset`} value={values.kind} disabled={connecting || compat.presets === null} onChange={(e) => compat.choosePreset(e.target.value as CompatHostKind)}>
          {(compat.presets ?? []).map((p) => <option key={p.kind} value={p.kind}>{p.label}</option>)}
        </select>
      </div>}
      <div className="providerAccounts__field">
        <label htmlFor={`${id}-name`}>Display name</label>
        <input id={`${id}-name`} type="text" value={values.displayName} maxLength={120} disabled={connecting} onChange={(e) => compat.change({ displayName: e.target.value })} />
      </div>
      <div className="providerAccounts__field">
        <label htmlFor={`${id}-url`}>Base URL</label>
        <input id={`${id}-url`} type="url" value={values.baseURL} spellCheck={false} disabled={connecting}
          aria-invalid={shownProblem && shownProblem.includes('base URL') ? true : undefined}
          placeholder="https://host.example/v1" onChange={(e) => compat.change({ baseURL: e.target.value })} />
      </div>
      <div className="providerAccounts__field">
        <label htmlFor={`${id}-key`}>API key</label>
        <input id={`${id}-key`} type="password" autoComplete="off" spellCheck={false} value={compat.key} disabled={connecting}
          placeholder="API key" onChange={(e) => compat.setKey(e.target.value)} />
      </div>
    </div>
    <fieldset disabled={connecting}>
      <legend>Price source</legend>
      {PRICE_CHOICES.map(([value, label]) => <label key={value} className="compatHost__radio">
        <input type="radio" name={`${id}-price`} value={value} checked={values.priceSource === value} onChange={() => compat.change({ priceSource: value })} />
        <span>{label}</span>
      </label>)}
    </fieldset>
    {values.priceSource === 'operator' && <div className="providerAccounts__fields">
      <div className="providerAccounts__field">
        <label htmlFor={`${id}-in`}>Input dollars per million tokens</label>
        <input id={`${id}-in`} inputMode="decimal" value={values.inputPrice} disabled={connecting} placeholder="0.25" onChange={(e) => compat.change({ inputPrice: e.target.value })} />
      </div>
      <div className="providerAccounts__field">
        <label htmlFor={`${id}-out`}>Output dollars per million tokens</label>
        <input id={`${id}-out`} inputMode="decimal" value={values.outputPrice} disabled={connecting} placeholder="1.00" onChange={(e) => compat.change({ outputPrice: e.target.value })} />
      </div>
    </div>}
    {shownProblem && <p className="providerAccounts__problem" role="status">{shownProblem}</p>}
    {compat.failure && <p className="providerAccounts__cause" role="alert"><StatusIndicator state={stateFor('failed')} />{compat.failure}</p>}
    {compat.success && <p className="compatHost__success" role="status"><StatusIndicator state={stateFor('completed')} />
      Connected. {compat.success.models.length} {compat.success.models.length === 1 ? 'model' : 'models'} found{compat.success.inventory_observed ? '' : ' (the host did not list its models)'}.</p>}
    {compat.note && <p className="providerAccounts__meta" role="status">{compat.note}</p>}
    {!embedded && <div className="providerAccounts__actions">
      {!compat.success && <button type="submit" className="providerAccounts__primary" disabled={!compat.canConnect}>{connecting ? 'Connecting' : 'Connect'}</button>}
      {connecting && <button type="button" onClick={() => void compat.cancel()}>Cancel connection</button>}
      <button type="button" disabled={connecting} onClick={onDone}>{compat.success ? 'Done' : 'Close'}</button>
    </div>}
    {embedded && connecting && <button type="button" onClick={() => void compat.cancel()}>Cancel connection</button>}
  </form>;
}
