import { useId } from 'react';
import { offeredPriceSources, PRICE_CHOICE_LABELS, priceProblem, type CompatPricePlace, type CompatPriceValues } from './compatPriceChoice';

/**
 * The price of an OpenAI-compatible host: the offered choices for where it is, the typed prices,
 * and one line under them that says why the choice changed or what the price still needs. The add form
 * and an account's Set price both use it. `focusFirst` puts the keyboard on the first choice when shown.
 */
export function CompatPriceFields({ place, values, note, disabled, legend = 'Price source', focusFirst = false, onChange }: {
  readonly place: CompatPricePlace; readonly values: CompatPriceValues; readonly note?: string; readonly disabled: boolean;
  readonly legend?: string; readonly focusFirst?: boolean; readonly onChange: (patch: Partial<CompatPriceValues>) => void;
}) {
  const id = useId();
  const problem = priceProblem(values, place);
  const typedNothing = values.inputPrice.trim() === '' && values.outputPrice.trim() === '';
  const line = note ?? problem;
  const lineClass = note || typedNothing ? 'providerAccounts__meta' : 'providerAccounts__problem';
  const why = line ? `${id}-why` : undefined;
  return <>
    <fieldset disabled={disabled} aria-describedby={why}>
      <legend>{legend}</legend>
      {offeredPriceSources(place).map((value, index) => <label key={value} className="compatHost__radio">
        <input type="radio" name={`${id}-price`} value={value} checked={values.priceSource === value} autoFocus={focusFirst && index === 0}
          onChange={() => onChange({ priceSource: value })} />
        <span>{PRICE_CHOICE_LABELS[value]}</span>
      </label>)}
    </fieldset>
    {values.priceSource === 'operator' && <div className="providerAccounts__fields">
      <div className="providerAccounts__field">
        <label htmlFor={`${id}-in`}>Input dollars per million tokens</label>
        <input id={`${id}-in`} inputMode="decimal" value={values.inputPrice} disabled={disabled} placeholder="0.25" aria-describedby={why}
          onChange={(e) => onChange({ inputPrice: e.target.value })} />
      </div>
      <div className="providerAccounts__field">
        <label htmlFor={`${id}-out`}>Output dollars per million tokens</label>
        <input id={`${id}-out`} inputMode="decimal" value={values.outputPrice} disabled={disabled} placeholder="1.00" aria-describedby={why}
          onChange={(e) => onChange({ outputPrice: e.target.value })} />
      </div>
      <div className="providerAccounts__field">
        <label htmlFor={`${id}-cached`}>Dollars per million cached input tokens (optional)</label>
        <input id={`${id}-cached`} inputMode="decimal" value={values.cachedPrice} disabled={disabled} placeholder="0.025" aria-describedby={`${id}-cached-help`}
          onChange={(e) => onChange({ cachedPrice: e.target.value })} />
        <small id={`${id}-cached-help`} className="providerAccounts__meta">Input the host reads from its cache. Without this price, that part is not counted and costs say “at least”.</small>
      </div>
    </div>}
    {line && <p id={why} className={lineClass} role="status">{line}</p>}
  </>;
}
