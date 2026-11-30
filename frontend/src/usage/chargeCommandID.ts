type ChargeInput = {
  readonly account_id: string;
  readonly vendor_id: string;
  readonly period_start: string;
  readonly period_end: string;
  readonly amount: string;
  readonly currency: string;
  readonly evidence_source: string;
  readonly supersedes_evidence_id?: string;
};

const pendingCommands = new Map<string, string>();

function keyFor(input: ChargeInput): string {
  return JSON.stringify([
    input.account_id, input.vendor_id, input.period_start, input.period_end,
    input.amount, input.currency, input.evidence_source, input.supersedes_evidence_id ?? '',
  ]);
}

// Module scope survives the Token usage dialog's component unmount/remount.
export function chargeCommandID(input: ChargeInput, create: () => string): { key: string; id: string } {
  const key = keyFor(input);
  let id = pendingCommands.get(key);
  if (!id) {
    id = create();
    pendingCommands.set(key, id);
  }
  return { key, id };
}

export function finishChargeCommand(key: string, outcome: 'saved' | 'not_written' | 'uncertain'): void {
  if (outcome !== 'uncertain') pendingCommands.delete(key);
}
