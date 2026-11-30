import { classifyChargeFailure, type ChargeAttempt, type ChargeOutcome } from './chargeOutcome';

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

// One entry per distinct charge. outstanding counts host requests that have
// been sent for the ID and not yet answered; running is the shared answer.
// unresolved is sticky: an earlier attempt for the ID ended uncertain, so the host
// may have saved it, and only a definite outcome for the ID (saved, or the host's
// charge_not_saved) lets the ID go.
type Entry = { readonly id: string; outstanding: number; unresolved: boolean; running?: Promise<ChargeOutcome> };
const pendingCommands = new Map<string, Entry>();

function keyFor(input: ChargeInput): string {
  return JSON.stringify([
    input.account_id, input.vendor_id, input.period_start, input.period_end,
    input.amount, input.currency, input.evidence_source, input.supersedes_evidence_id ?? '',
  ]);
}

// Module scope survives the Token usage dialog's component unmount/remount.
export function chargeCommandID(input: ChargeInput, create: () => string): { key: string; id: string } {
  const key = keyFor(input);
  let entry = pendingCommands.get(key);
  if (!entry) {
    entry = { id: create(), outstanding: 0, unresolved: false };
    pendingCommands.set(key, entry);
  }
  return { key, id: entry.id };
}

/** Whether a request for this exact charge is still waiting for the host. */
export function chargeRequestOutstanding(input: ChargeInput): boolean {
  return (pendingCommands.get(keyFor(input))?.outstanding ?? 0) > 0;
}

/**
 * Sends the charge, or joins the request already outstanding for it. A dialog
 * that was closed and reopened therefore never sends a second concurrent request
 * for the same charge; it waits for the one in flight and shows its outcome.
 * The command ID is forgotten only when the outcome for it is definite (saved,
 * or refused with nothing written), no request for it is still outstanding, and
 * no earlier attempt for it is unresolved. An attempt the bridge refused before
 * sending ('unsent') proves nothing about an earlier uncertain one.
 */
export function submitCharge(input: ChargeInput, create: () => string, record: (commandID: string) => Promise<unknown>):
  { joined: boolean; outcome: Promise<ChargeOutcome> } {
  const { key, id } = chargeCommandID(input, create);
  const entry = pendingCommands.get(key) as Entry;
  if (entry.running) return { joined: true, outcome: entry.running };
  entry.outstanding += 1;
  const outcome = new Promise<unknown>((resolve) => resolve(record(id))).then((): ChargeAttempt => ({ kind: 'saved' }), classifyChargeFailure).then((attempt): ChargeOutcome => {
    entry.outstanding -= 1;
    if (entry.outstanding === 0) entry.running = undefined;
    let result: ChargeOutcome;
    if (attempt.kind !== 'unsent') result = attempt;
    else if (entry.unresolved) result = { kind: 'uncertain', message: `${attempt.message} An earlier attempt for this charge could not be confirmed saved; retrying is safe.` };
    else result = { kind: 'not_saved', message: attempt.message };
    if (result.kind === 'uncertain') entry.unresolved = true;
    else if (attempt.kind !== 'unsent') entry.unresolved = false;
    if (!entry.unresolved && entry.outstanding === 0 && pendingCommands.get(key) === entry) pendingCommands.delete(key);
    return result;
  });
  entry.running = outcome;
  return { joined: false, outcome };
}
