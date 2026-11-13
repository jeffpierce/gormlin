import type { UIEventInput } from '../bridge/uiEventClient';
import type { ProviderTopologyObservation } from '../admin/providerTopologyObservation';
import type { RouteModelChoice } from './routeModelChoice';
import { sameRouteModelSelection } from './routeModelChoice';
import type { Inventory } from './composerModelInventory';
import { isChatCapableModel, unmappedModelNoteCode } from './composerModelReason';
import { currentModelLineKeys, orderModelLines, sortBasis, splitModelChoices } from './modelLineGroups';
import type { ComposerModelOption } from './useComposerModelOptions';
import { imageInputSupport, type ImageInputSupport } from '../bridge/modelCapabilities';

// Reaches the host through client.uiEvent -> internal/bridge/route_ui_event.go,
// which logs under debug module "ui.events" (selected by ui.events, ui, or all).
const ID_LIST_CHARS = 200; // the bridge truncates every field at 256 characters
const ID_LIST_MAX = 50;

/** True when the live config selects the module that receives these events. */
export function pickerDebugSelected(modules: readonly string[] | undefined): boolean {
  return (modules ?? []).some((name) => name === 'all' || name === 'ui' || name === 'ui.events');
}

function idList(ids: readonly string[]): { text: string; omitted: number } {
  let text = '', used = 0;
  for (const id of ids) {
    if (used >= ID_LIST_MAX || text.length + id.length + 1 > ID_LIST_CHARS) break;
    text += (text ? ',' : '') + id;
    used += 1;
  }
  return { text, omitted: ids.length - used };
}

/** Built only while ui.events debug is selected: one event per route plus the selection outcome. */
export function composerPickerEvents(options: readonly ComposerModelOption[], view: ProviderTopologyObservation['view'],
  inventories: ReadonlyMap<string, Inventory>, selected: RouteModelChoice | null): UIEventInput[] {
  if (!view) return [];
  const ordered = orderModelLines(options), shown = currentModelLineKeys(ordered);
  const events: UIEventInput[] = [];
  for (const route of view.routes) {
    const reply = inventories.get(route.route_instance_id)?.reply;
    if (!reply?.inventory_observed) continue;
    const rows = ordered.filter((row) => row.routeId === route.route_instance_id && row.modelId !== '' && !row.key.startsWith('saved:'));
    const top = rows.filter((row) => shown.has(row.key));
    const excluded = idList(reply.models.filter((model) => !isChatCapableModel(model)).map((model) => model.id));
    const topIds = idList(Array.from(new Set(top.map((row) => row.modelId))));
    const images = (support: ImageInputSupport) => rows.filter((row) => imageInputSupport(row.capabilities) === support).length;
    events.push({ level: 'debug', event: 'composer.model_picker_route', surface: 'chat', fields: {
      route: route.route_instance_id, account: route.account_id, config_revision: view.config_revision,
      route_generation: route.generation, options_in: reply.models.length,
      excluded_non_chat: reply.models.filter((model) => !isChatCapableModel(model)).length,
      excluded_ids: excluded.text, excluded_omitted: excluded.omitted,
      options_shown_top: top.length, top_ids: topIds.text, top_omitted: topIds.omitted,
      options_in_more: rows.length - top.length, sort_basis: sortBasis(rows),
      image_input_accepted: images('accepted'), image_input_not_accepted: images('not_accepted'),
      image_input_not_reported: images('not_reported') } });
    // The route record is at the 16-field limit (uiEventClient.ts, route_ui_event.go), so a note code with no
    // plain words, which the row shows as "Model note · see Admin › Providers", is named in its own record.
    const unmapped = reply.models.flatMap((model) => unmappedModelNoteCode(model.unavailable_reason) ?? []);
    if (unmapped.length > 0) {
      const codes = idList(Array.from(new Set(unmapped)));
      events.push({ level: 'debug', event: 'composer.model_picker_notes', surface: 'chat', fields: {
        route: route.route_instance_id, account: route.account_id, config_revision: view.config_revision,
        route_generation: route.generation, decision: 'row_shows_admin_pointer', unmapped_note_models: unmapped.length,
        unmapped_note_codes: codes.text, unmapped_note_codes_omitted: codes.omitted } });
    }
  }
  const real = options.find((option) => selected && option.routeModel && !option.key.startsWith('saved:')
    && sameRouteModelSelection(option.routeModel, selected));
  const { primary } = splitModelChoices(ordered, shown, real?.key);
  events.push({ level: 'debug', event: 'composer.model_picker_selection', surface: 'chat', fields: {
    selected_key: !selected ? null : selected.pool_id ? `pool:${selected.pool_id}${selected.account_id ? `|${selected.route_instance_id}|${selected.execution_mode}` : ''}` : `${selected.route_instance_id}|${selected.vendor_model_id}|${selected.execution_mode}`,
    selected_found: real !== undefined,
    selected_in: !selected ? 'none' : !real ? 'saved_fallback' : primary.some((option) => option.key === real.key) ? 'top' : 'more',
    selected_image_input: selected ? imageInputSupport(real?.capabilities) : null,
    options_total: options.length } });
  return events;
}

/** A pick the shell refused before reaching the host. Warn level is a receipt, so it is logged without --debug. */
export function pickerRefusalEvent(conversationId: string | null, optionKey: string, cause: string, optionsTotal: number): UIEventInput {
  return { level: 'warn', event: 'composer.model_choice.refused', surface: 'chat', ...(conversationId ? { conversation_id: conversationId } : {}),
    cause, fields: { option_key: optionKey, options_total: optionsTotal } };
}
