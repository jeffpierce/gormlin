import { useCallback, useRef } from 'react';
import type { ComposerModelOption } from './composerModelOptionTypes';

const MIN_GAP_MS = 30_000;

/** The host prices a listing from the pricing catalog at the moment it is read; a menu listed before the catalog
 * could name that model keeps "unpriced". Touching the model chip lists again, at most every 30 s, while some
 * listed model has no price (a model nobody prices, such as a local one, costs one cheap re-read per 30 s). */
export function useModelPriceRefresh(options: readonly ComposerModelOption[], reload: () => Promise<void>): () => void {
  const last = useRef(0);
  return useCallback(() => {
    const unpriced = options.some((option) => option.modelId && option.routeModel && !option.routeModel.pool_id && !option.unavailableReason && !option.listedPrice);
    if (!unpriced || Date.now() - last.current < MIN_GAP_MS) return;
    last.current = Date.now();
    void reload();
  }, [options, reload]);
}
