export type ChargeOutcome =
  | { readonly kind: 'saved' }
  | { readonly kind: 'not_saved'; readonly message: string }
  | { readonly kind: 'uncertain'; readonly message: string };

// What one request attempt reported. 'unsent' is the bridge's typed statement that
// THIS attempt never left the page; it says nothing about an earlier attempt for
// the same command ID, so chargeCommandID.ts turns it into not_saved or uncertain
// once it knows whether an earlier attempt is unresolved.
export type ChargeAttempt = ChargeOutcome | { readonly kind: 'unsent'; readonly message: string };

// The host's typed cause_detail for a charge it refused with the usage log
// untouched (internal/subscriptioncomparison.OutcomeNotSaved). Anything else
// about a failed request is uncertain: the host may have saved the charge.
const NOT_SAVED = 'charge_not_saved';
const FALLBACK = 'Charge evidence could not be recorded.';

function field(source: unknown, name: string): unknown {
  return typeof source === 'object' && source !== null ? (source as Record<string, unknown>)[name] : undefined;
}

/** Classifies whatever a charge request rejected with. The production bridge
 * rejects with a plain BridgeFailure object (bridge/pendingRequests.ts), not an
 * Error, so the message and the typed fields are read from the object itself. */
export function classifyChargeFailure(cause: unknown): ChargeAttempt {
  const raw = field(cause, 'message');
  const message = typeof raw === 'string' && raw.trim() !== '' ? raw : FALLBACK;
  // The host's own typed answer outranks the bridge's delivery note.
  if (field(cause, 'cause_detail') === NOT_SAVED) return { kind: 'not_saved', message };
  if (field(cause, 'cause_detail') === 'charge_uncertain') return { kind: 'uncertain', message };
  if (field(cause, 'delivery') === 'unsent') return { kind: 'unsent', message };
  return { kind: 'uncertain', message: `${message} Gormlin could not confirm whether the charge was saved; retrying is safe.` };
}
