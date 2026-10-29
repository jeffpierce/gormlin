import { effortLevelLabel, type EffortBasis } from '../bridge/modelCapabilities';
import type { InheritedEffort } from './composerChipState';

/** The Effort chip's explanations: where a model's levels came from, and why an effort is or isn't sent. */

export const NO_EFFORT_REASON = 'This model does not advertise reasoning-effort levels, so no effort setting is sent.';

const listed = (levels: readonly string[]): string => {
  const labels = levels.map(effortLevelLabel);
  return labels.length < 2 ? labels.join('') : `${labels.slice(0, -1).join(', ')} and ${labels[labels.length - 1]}`;
};
/** Names the intersection the host used; it decides pro from the catalog entry or stripped base name, never the listed ID. */
const acceptedBy = (basis: EffortBasis): string => `which every ${basis.pro === true ? 'OpenAI pro model' : 'OpenAI reasoning model'} with published levels accepts`;

/** Why nothing is sent for a model that offers no levels, naming the actual cause when Gormlin knows it. */
export function noEffortReason(modelId: string, basis: EffortBasis | undefined, observed: boolean): string {
  if (modelId === '' && basis === undefined) return 'No model is chosen yet, so no effort setting is sent.';
  const model = modelId || 'this model';
  switch (basis?.kind) {
    case 'not_reasoning':
      return `OpenAI's page for ${basis.model ?? model} lists no reasoning support, so no effort setting is sent.`;
    case 'effort_not_accepted':
      return `${model} is an OpenAI reasoning model that predates the effort setting and rejects it, so no effort setting is sent.`;
    case 'unrecognized':
      return `OpenAI's model list reports no effort facts, and ${model} is neither in Gormlin's OpenAI catalog nor named like a reasoning model, so no effort setting is sent.`;
    default:
      return observed ? NO_EFFORT_REASON : `${NO_EFFORT_REASON} The model's facts have not been observed yet.`;
  }
}

/** Where the offered levels came from when Gormlin supplied them (OpenAI lists no effort facts). */
export function levelsBasisNote(modelId: string, basis: EffortBasis | undefined, levels: readonly string[]): string | undefined {
  switch (basis?.kind) {
    case 'published':
      return basis.model && basis.model !== modelId
        ? `Levels from OpenAI's ${basis.model} page; ${modelId} is a snapshot, alias or fine-tune of it.`
        : `Levels from OpenAI's ${modelId} page.`;
    case 'unpublished':
      return `OpenAI marks ${basis.model ?? modelId} as a reasoning model but publishes no effort levels for it, so Gormlin offers ${listed(levels)}, ${acceptedBy(basis)}.`;
    case 'family':
      return `${modelId} isn't in Gormlin's OpenAI catalog, but its name marks an OpenAI reasoning model, so Gormlin offers ${listed(levels)}, ${acceptedBy(basis)}.`;
    default:
      return undefined;
  }
}

const settingName = (source: string): string => source === 'chat' ? 'Your chat override' : source === 'agent' ? 'The agent default' : 'The Admin default';

/**
 * A chat/agent/Admin effort the request won't carry as set: the model has no effort control, or the level
 * isn't one it offers. Mirrors the host's "configured effort not sent as configured" warning.
 */
export function unsentSettingNote(chat: string, inherited: InheritedEffort, sent: string, levels: readonly string[]): string | undefined {
  const configured = chat !== '' ? { value: chat, source: 'chat' } : inherited;
  if (configured.value === '' || configured.value === 'provider_default' || configured.value === sent) return undefined;
  const name = `${settingName(configured.source)} ${effortLevelLabel(configured.value)}`;
  return levels.length === 0 ? `${name} is not sent.` : `${name} isn't one of this model's levels, so ${effortLevelLabel(sent)} is sent.`;
}
