import type { ProviderModel } from '../bridge/generated/providers.gen';
import type { ProviderTopologyRoute } from '../bridge/generated/providers.gen';
import type { SourceModelsReply } from '../bridge/generated/providers.gen';
import { routeChoiceFor } from '../bridge/routeModelChoices';
import type { RouteModelChoice } from './routeModelChoice';
import type { ComposerModelOption } from './useComposerModelOptions';

export const MODEL_PROVIDER_REMOVED_NOTICE = 'Model unavailable: its provider was removed. Choose another model.';
export const MODEL_PROVIDER_DISABLED_NOTICE = 'Model unavailable: its provider account is disabled. Choose another model.';
export const MODEL_ROUTE_REMOVED_NOTICE = 'Model unavailable: its provider route was removed. Choose another model.';

export const composerModelOptionKey = (choice: Pick<RouteModelChoice, 'account_id' | 'route_instance_id' | 'vendor_model_id' | 'execution_mode'>) =>
  JSON.stringify([choice.account_id, choice.route_instance_id, choice.vendor_model_id, choice.execution_mode]);

const retiredGeminiModel = 'gormlin: gemini_model_retired_http_404';
/** A model Ollama still lists and answers 410 Gone for (internal/provider/ollama RetiredModelNote): not a choice. */
const retiredOllamaModel = 'ollama: model_retired';
const retiredGeminiReason = 'Gemini rejected a send for this model with HTTP 404 and marked it unavailable to this credential. A successful model listing cannot confirm acceptance; a completed send clears the mark. Refresh models after a successful send to update the picker.';

/** Provider inventory notes describe the candidate; they never decide selection. */
export function composerModelOption(model: ProviderModel, route: ProviderTopologyRoute, shortname: string,
  reply: SourceModelsReply, mode: 'ordinary' | 'native_agent'): ComposerModelOption {
  const routeModel = routeChoiceFor(model.id, route, reply, mode);
  return { key: composerModelOptionKey({ account_id: route.account_id, route_instance_id: route.route_instance_id,
    vendor_model_id: model.id, execution_mode: mode }), accountId: route.account_id, shortname,
    routeId: route.route_instance_id, routeLabel: route.label, modelId: model.id, label: model.display_name ?? model.id,
    mode, routeModel, capabilities: model.capabilities, line: model.line, releasedAt: model.released_at, createdAt: model.created_at,
    inputTokenLimit: model.input_token_limit, listedPrice: model.listed_price,
    modelNote: model.unavailable_reason,
    unavailableReason: model.unavailable_reason === retiredGeminiModel ? retiredGeminiReason
      : model.unavailable_reason === retiredOllamaModel ? retiredOllamaModel
      : routeModel ? undefined : 'Route payer or observed model provenance is unavailable.' };
}

export function canSelectComposerModel(option: ComposerModelOption): boolean {
  return !option.unavailableReason && option.routeModel !== undefined;
}

/** Mouse, keyboard and the hook commit the same exact coordinate or no choice. */
export function activateComposerModelOption(option: ComposerModelOption,
  onSelect?: (choice: RouteModelChoice, key: string) => void): boolean {
  if (!canSelectComposerModel(option) || !option.routeModel) return false;
  onSelect?.(option.routeModel, option.key);
  return true;
}
