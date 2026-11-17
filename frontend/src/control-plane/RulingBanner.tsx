import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import type { RulingBannerState } from './useRulingBanner';

/** Shown only while rulings wait on the person: how many, and Rule on it. Whether the count was read on this page or
 * from an older read is the host's bookkeeping; Rule on it opens the holds as they are now. */
export function RulingBanner({ model }: { readonly model: RulingBannerState }) {
  if (!model.observed || (model.count === 0 && !model.pageBound)) return null;
  const count = model.count === 0 ? 'Rulings' : model.count === 1 && !model.pageBound ? '1 ruling' : `${model.count}${model.pageBound ? '+' : ''} rulings`;
  return <div className="layout__holds-banner" role="status">
    <StatusIndicator state={stateFor('holding')} showWord={false} />
    <span className="layout__holds-text">{count} waiting</span>
    <button type="button" onClick={model.onRule}>Rule on it</button>
  </div>;
}

export default RulingBanner;
