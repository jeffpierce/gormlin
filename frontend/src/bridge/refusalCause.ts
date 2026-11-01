/**
 * The closed refusal vocabulary of contracts/catalog/wire-contract.v1.md
 * ("Refusal cause vocabulary", additive amendment of 2026-09-21).
 * Mirrors internal/seam/refusal_cause.go.
 *
 * One ErrorCode covers many refusals, so a surface that wants one glyph+word
 * for a refusal would otherwise have to parse the message string. cause_type is
 * that classification and nothing else: it is optional, never free text, and
 * never carries secret material. An absent or unrecognized value means
 * unclassified, and the surface falls back to the code.
 */
import { stateFor, type PresentationState } from '../state-vocab';

export type RefusalCause =
  // Shape of the request itself.
  | 'malformed-request'
  | 'request-too-large'
  | 'unknown-schema'
  | 'unknown-action'
  | 'missing-coordinates'
  // Availability of the host side of the seam.
  | 'capability-not-wired'
  | 'startup-incomplete'
  | 'host-closed'
  | 'dependency-unavailable'
  | 'busy'
  | 'queue-full'
  // Identity and ordering.
  | 'generation-stale'
  | 'revision-conflict'
  | 'target-not-found'
  // Credential, policy, and the far side.
  | 'credential-unavailable'
  | 'auth-rejected'
  | 'policy-hold'
  | 'provider-unavailable'
  | 'rate-limited'
  | 'content-refused'
  // Lifetime of this operation.
  | 'cancelled'
  | 'deadline-exceeded'
  // Observation, and the classified last resort.
  | 'observation-unavailable'
  | 'internal-error';

/** The vocabulary in contract order. */
export const REFUSAL_CAUSES: readonly RefusalCause[] = [
  'malformed-request', 'request-too-large', 'unknown-schema', 'unknown-action', 'missing-coordinates',
  'capability-not-wired', 'startup-incomplete', 'host-closed', 'dependency-unavailable', 'busy', 'queue-full',
  'generation-stale', 'revision-conflict', 'target-not-found',
  'credential-unavailable', 'auth-rejected', 'policy-hold', 'provider-unavailable', 'rate-limited', 'content-refused',
  'cancelled', 'deadline-exceeded',
  'observation-unavailable', 'internal-error',
];

/**
 * Narrow an untrusted reply field. Anything the host did not send from the
 * closed set reads as unclassified, so an unknown value can never reach a
 * surface as text.
 */
export const asRefusalCause = (value: unknown): RefusalCause | undefined =>
  typeof value === 'string' && (REFUSAL_CAUSES as readonly string[]).includes(value)
    ? value as RefusalCause
    : undefined;

/** Duck-types an unknown thrown/received value for a `cause_type` field, narrowed to the closed set. */
export const causeTypeOf = (error: unknown): RefusalCause | undefined =>
  error && typeof error === 'object' && 'cause_type' in error
    ? asRefusalCause((error as { readonly cause_type?: unknown }).cause_type)
    : undefined;

/** One glyph state plus a short (1-3 word) label per refusal cause. Never a paragraph. */
export interface RefusalPresentation { readonly state: PresentationState; readonly word: string }

const REFUSAL_PRESENTATION: Readonly<Record<RefusalCause, RefusalPresentation>> = {
  'malformed-request': { state: stateFor('failed'), word: 'Malformed request' },
  'request-too-large': { state: stateFor('failed'), word: 'Request too large' },
  'unknown-schema': { state: stateFor('failed'), word: 'Unknown schema' },
  'unknown-action': { state: stateFor('failed'), word: 'Unknown action' },
  'missing-coordinates': { state: stateFor('failed'), word: 'Missing coordinates' },
  'capability-not-wired': { state: stateFor('unavailable'), word: 'Not wired' },
  'startup-incomplete': { state: stateFor('holding'), word: 'Starting up' },
  'host-closed': { state: stateFor('unavailable'), word: 'Host closed' },
  'dependency-unavailable': { state: stateFor('unavailable'), word: 'Dependency unavailable' },
  busy: { state: stateFor('holding'), word: 'Busy' },
  'queue-full': { state: stateFor('holding'), word: 'Queue full' },
  'generation-stale': { state: stateFor('stale'), word: 'Stale' },
  'revision-conflict': { state: stateFor('stale'), word: 'Changed underneath' },
  'target-not-found': { state: stateFor('failed'), word: 'Not found' },
  'credential-unavailable': { state: stateFor('unavailable'), word: 'Credential unavailable' },
  'auth-rejected': { state: stateFor('denied'), word: 'Auth rejected' },
  'policy-hold': { state: stateFor('gated'), word: 'Policy hold' },
  'provider-unavailable': { state: stateFor('unavailable'), word: 'Provider unavailable' },
  'rate-limited': { state: stateFor('holding'), word: 'Rate limited' },
  'content-refused': { state: stateFor('denied'), word: 'Refused' },
  cancelled: { state: stateFor('cancelled'), word: 'Cancelled' },
  'deadline-exceeded': { state: stateFor('failed'), word: 'Timed out' },
  'observation-unavailable': { state: stateFor('unavailable'), word: 'Not observed' },
  'internal-error': { state: stateFor('failed'), word: 'Internal error' },
};

/** Looks up the glyph+word for a classified cause. Undefined means unclassified: the caller falls back to its code mapping. */
export const refusalPresentation = (cause: RefusalCause | undefined): RefusalPresentation | undefined =>
  cause ? REFUSAL_PRESENTATION[cause] : undefined;
