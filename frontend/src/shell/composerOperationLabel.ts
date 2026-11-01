import type { ComposerOperation } from './composerTypes';

export function operationStateLabel(state: ComposerOperation['state']): string {
  switch (state) {
    case 'requested': return 'requested; waiting for host acceptance';
    case 'pending': return 'accepted; running';
    case 'cancelling': return 'cancellation requested';
    case 'completed': return 'completed';
    case 'cancelled': return 'cancelled';
    case 'failed': return 'failed';
    case 'held': return 'held';
    case 'interrupted': return 'interrupted';
  }
}
