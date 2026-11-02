import type { ModelBindingId } from './wireIds';
import type { HostReadyBinding } from './generated/hostEvents.gen';

/** One binding row as the page holds it. The wire row is HostReadyBinding (Go:
 * hostwire.HostReadyBinding); the page brands the id and, after a topology
 * read, may refresh the display labels and the billing class, which host
 * ready does not carry. */
export type HostBinding = Omit<HostReadyBinding, 'model_binding_id' | 'account_label' | 'billing_lane_label' | 'route_label'> & {
  readonly model_binding_id: ModelBindingId;
  readonly account_label?: string; readonly billing_lane_label?: string; readonly route_label?: string;
  readonly intended_class?: string;
};
