/** Money amounts travel as exact finite-decimal text; these compare it without floating point. */
export const isFiniteMoneyDecimal = (value: string): boolean => value.length <= 128 && /^(?:0|[0-9]+)(?:\.[0-9]+)?$/.test(value);

export const compareMoneyDecimals = (left: string, right: string): number => {
  if (!isFiniteMoneyDecimal(left) || !isFiniteMoneyDecimal(right)) throw new Error('Money values must be finite decimal text.');
  const parts = (raw: string) => {
    const [whole, fraction = ''] = raw.split('.');
    const integerPart = whole.replace(/^0+(?=\d)/, '');
    return { fraction, digits: BigInt(`${integerPart}${fraction}`) };
  };
  const a = parts(left), b = parts(right), scale = Math.max(a.fraction.length, b.fraction.length);
  const av = a.digits * 10n ** BigInt(scale - a.fraction.length), bv = b.digits * 10n ** BigInt(scale - b.fraction.length);
  return av < bv ? -1 : av > bv ? 1 : 0;
};
