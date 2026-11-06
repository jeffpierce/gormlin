import type { ComposerChipState } from './composerChipState';

type PoolEffortChip = Pick<ComposerChipState, 'effortLevel' | 'effortOverride' | 'effortSource' | 'thinking' | 'effort' | 'effortOptions'>;

/** What a route pool or Auto does with effort, read from the members' declared efforts (the host's pool state):
 * every member "auto" is Auto effort (the level picks low, medium or high); any other declared effort is the
 * pool's own. No member declaring one leaves the usual chat, agent and Admin sources to apply, so no chip here.
 * The one option is shown disabled under noEffortValue, the chip's existing "nothing to choose" slot. */
export function poolEffortChip(poolEffort: readonly string[] | undefined, noEffortValue: string): PoolEffortChip | null {
  if (!poolEffort || !poolEffort.some((effort) => effort !== '')) return null;
  const auto = poolEffort.every((effort) => effort === 'auto');
  const label = auto ? 'Auto effort' : 'Pool effort';
  const reason = auto ? 'This pool sets effort for each message from the level it picks: low, medium or high.'
    : 'Each member of this pool applies the effort its pool setting declares.';
  return { effortLevel: noEffortValue, effortOverride: noEffortValue, effortSource: 'model', thinking: null,
    effort: { advertised: { levels: [] }, selected: '', source: 'none', basis: 'pool' },
    effortOptions: [{ value: noEffortValue, label, disabledReason: reason }] };
}
