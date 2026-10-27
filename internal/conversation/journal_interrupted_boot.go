package conversation

import "context"

// SettleInterruptedDispatches is the boot-time chat sweep. Operations live in
// process only, so a restart leaves none active and there is nothing to
// settle; a running job is shown interrupted by the jobs home instead.
func (s *Store) SettleInterruptedDispatches(ctx context.Context) error {
	s.log.Debug("conversation.dispatch.boot_sweep", "module", "conversation", "active_intents_from_previous_process", 0)
	return ctx.Err()
}
