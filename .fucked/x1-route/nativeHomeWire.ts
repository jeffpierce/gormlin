/** Wire projection of seam.NativeHomeAffinity. V2 homes are account-owned;
 * only historical V1 homes carry a subject pin. Zero homes omit both pins. */
export interface NativeHomeAffinity {
  readonly layout_version: number;
  readonly home_id: string;
  readonly account_id: string;
  readonly namespace: string;
  readonly pin_id?: string;
  readonly pin_revision?: number;
}

const object = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);
const absentPin = (value: Record<string, unknown>): boolean =>
  (value.pin_id === undefined || value.pin_id === '')
  && (value.pin_revision === undefined || value.pin_revision === 0);

export function isEmptyNativeHome(value: unknown): boolean {
  return object(value) && value.layout_version === 0 && value.home_id === ''
    && value.account_id === '' && value.namespace === '' && absentPin(value);
}

export function parseNativeHome(value: unknown, label: string, allowEmpty = false): NativeHomeAffinity {
  const fail = (): never => { throw new Error(`Malformed ${label}.`); };
  if (!object(value)) return fail();
  if (allowEmpty && isEmptyNativeHome(value)) return value as unknown as NativeHomeAffinity;
  if (![1, 2].includes(value.layout_version as number)
    || !['home_id', 'account_id', 'namespace'].every((key) => typeof value[key] === 'string' && value[key] !== '')) return fail();
  if (value.layout_version === 1) {
    if (typeof value.pin_id !== 'string' || value.pin_id === ''
      || !Number.isSafeInteger(value.pin_revision) || (value.pin_revision as number) <= 0) return fail();
  } else if (!absentPin(value)) return fail();
  return value as unknown as NativeHomeAffinity;
}
