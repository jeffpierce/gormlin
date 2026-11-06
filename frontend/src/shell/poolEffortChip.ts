import { effortLevelLabel } from '../bridge/modelCapabilities';
import type { ComposerChipState } from './composerChipState';

type PoolEffortChip = Pick<ComposerChipState, 'effortLevel' | 'effortOverride' | 'effortSource' | 'thinking' | 'effort' | 'effortOptions'>;

/** What a route pool or Auto does with effort, read from the members' declared efforts (the host's pool state):
 * every member "auto" is "Effort: Auto" (the host judges it per message); every member the same fixed effort names
 * it; a mix says the pool sets it. No member declaring one leaves the usual chat, agent and Admin sources to apply,
 * so no chip here. The one option is shown disabled under noEffortValue, the chip's existing "nothing to choose" slot. */
export function poolEffortChip(poolEffort: readonly string[] | undefined, noEffortValue: string): PoolEffortChip | null {
  if (!poolEffort || !poolEffort.some((effort) => effort !== '')) return null;
  const first = poolEffort[0];
  const same = poolEffort.every((effort) => effort === first);
  const auto = same && first === 'auto';
  const label = auto ? 'Effort: Auto' : same ? `Effort: ${effortLevelLabel(first)}` : 'Effort: set by pool';
  const reason = auto ? 'Auto picks the effort for each message; the route line under the reply shows what it chose.'
    : same ? `This pool sends ${effortLevelLabel(first)} effort on every message.`
      : 'Each member of this pool applies the effort its pool setting declares; the route line under the reply shows what ran.';
  return { effortLevel: noEffortValue, effortOverride: noEffortValue, effortSource: 'model', thinking: null,
    effort: { advertised: { levels: [] }, selected: '', source: 'none', basis: 'pool' },
    effortOptions: [{ value: noEffortValue, label, disabledReason: reason }] };
}
