package heartbeatruntime

import "github.com/jeffpierce/gormlin/internal/seam"

// withListening fills a trigger schedule's read-time Listening from the MCP
// client's own account of that (server, uri) subscription. The store never
// persists it; without an account (no reader, or the client does not know the
// pair) Listening stays absent rather than guessed.
func (s *Service) withListening(schedule seam.HeartbeatSchedule) seam.HeartbeatSchedule {
	schedule.Listening = nil
	if schedule.Trigger == nil || s.Subscriptions == nil {
		return schedule
	}
	if state, ok := s.Subscriptions(schedule.Trigger.Server, schedule.Trigger.URI); ok {
		schedule.Listening = &state
	}
	return schedule
}

// returned is withListening for a store reply: an error passes through untouched.
func (s *Service) returned(schedule seam.HeartbeatSchedule, err error) (seam.HeartbeatSchedule, error) {
	if err != nil {
		return schedule, err
	}
	return s.withListening(schedule), nil
}
