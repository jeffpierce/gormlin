/**
 * Gormlin's own sentence for an image route the account has not opted in to,
 * shown beside the composer before anyone asks for an image (the project lead's ruling
 * "B": hosted image generation is a per-account opt-in, default off, and the
 * user is told why, never left to the model's wording). The host decides both
 * facts: the model's image_output capability (openai.HostsImageGeneration)
 * and the account's image_generation opt-in on the provider topology. The
 * same sentence is provider.ImageGenerationOffNotice, which the model is told.
 */
import type { ProviderTopology } from '../bridge/generated/providers.gen';
import type { ModelCapabilities } from '../bridge/modelCapabilities';

export const IMAGE_GENERATION_OFF_NOTICE = 'Image generation is off for this account — enable it in Admin → Providers.';

export function imageOutputNotice(view: ProviderTopology | null | undefined, accountID: string | undefined,
  capabilities: ModelCapabilities | undefined): string | undefined {
  if (!view || !accountID || capabilities?.image_output !== 'account_opt_in') return undefined;
  const account = view.accounts.find((item) => item.account_id === accountID);
  if (!account || !account.enabled || account.image_generation === true) return undefined;
  return IMAGE_GENERATION_OFF_NOTICE;
}
