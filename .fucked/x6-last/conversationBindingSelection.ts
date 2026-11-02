import type { ConversationHydrationReply } from '../bridge/generated/conversation.gen';
import type { HostBinding } from '../bridge/hostBindingWire';
import type { BindingCoordinate } from '../bridge/generated/providers.gen';

export interface BindingSelectionHold {
  readonly message: string;
  readonly recorded: BindingCoordinate;
  readonly current?: HostBinding;
}

/** FINDING: the host's hydration reply has never carried this field (the Go ConversationHydrationReply has no
 * last_accepted_binding; the saved route/model comes back as model_choice instead), so on the real wire this
 * stays absent and the restoration below is inert. Kept as page-only so the existing behavior is unchanged. */
type HydrationWithLastAccepted = ConversationHydrationReply & {
  readonly last_accepted_binding?: { readonly binding: BindingCoordinate; readonly conversation_sequence: number } | null;
};

export function lastAcceptedBinding(reply: HydrationWithLastAccepted) {
  const observation = reply.last_accepted_binding;
  if (observation == null) return null;
  const b = observation.binding;
  if (!b || !Number.isSafeInteger(observation.conversation_sequence) || observation.conversation_sequence < 1
    || observation.conversation_sequence > reply.snapshot_sequence || !Number.isSafeInteger(b.route_generation) || b.route_generation < 1
    || !['ordinary', 'native_agent'].includes(b.execution_mode)
    || [b.model_binding_id, b.account_id, b.route_instance_id, b.route_type_id, b.vendor_model_id].some((value) =>
      typeof value !== 'string' || value === '')) {
    throw new Error('The saved binding observation is not qualified by this conversation snapshot.');
  }
  return observation;
}

export function restoredBindingHold(selection: { readonly selectedBindingId: string; readonly restoredBinding: BindingCoordinate | null },
  bindings: readonly HostBinding[]): BindingSelectionHold | null {
  const recorded = selection.restoredBinding;
  if (recorded == null) return null;
  const current = bindings.find((binding) => binding.model_binding_id === selection.selectedBindingId);
  if (!current) return { recorded, message: 'The saved model binding is unavailable in the current catalog. Choose an available binding explicitly before sending.' };
  // Generation can legitimately advance after route reactivation. The semantic
  // account/route/model tuple cannot change under a restored selection silently.
  if (current.model_binding_id !== recorded.model_binding_id || current.account_id !== recorded.account_id
    || current.route_instance_id !== recorded.route_instance_id || current.route_type_id !== recorded.route_type_id
    || current.vendor_model_id !== recorded.vendor_model_id || current.execution_mode !== recorded.execution_mode) {
    return { recorded, current, message: 'The current binding no longer matches the saved account, route, model and mode, or its route identity is unavailable. Sending is held until you explicitly choose a current binding.' };
  }
  return null;
}
