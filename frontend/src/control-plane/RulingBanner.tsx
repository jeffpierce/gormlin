import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import type { RulingBannerState } from './useRulingBanner';

export function RulingBanner({ model }: { readonly model: RulingBannerState }) {
  if ((!model.observed && !model.error) || (model.observed && model.count === 0 && !model.pageBound && !model.error)) return null;
  const count = model.count === 1 ? '1 ruling' : `${model.count} rulings`;
  const detail = [
    model.pageBound ? 'observed on this page; more holds exist' : undefined,
    model.stale ? 'observation is stale' : undefined,
  ].filter(Boolean).join(' · ');
  return <div className="layout__holds-banner" role="status">
    <StatusIndicator state={stateFor(model.stale ? 'unknown' : 'holding')} showWord={false} />
    <span className="layout__holds-text">{model.observed ? `${model.stale ? 'Last observed: ' : ''}${count} waiting` : 'Rulings have not been observed'}{detail ? ` · ${detail}` : ''}{model.error ? ` · ${model.error}` : ''}</span>
    <button type="button" onClick={model.onRule} disabled={model.stale || model.count === 0}>Rule on it</button>
  </div>;
}

export default RulingBanner;
