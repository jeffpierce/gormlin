import type { HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';
import type { HeartbeatSettings } from '../bridge/heartbeatClient';

const timingOf = (schedule: HeartbeatSchedule) => schedule.trigger ? { trigger: schedule.trigger }
  : schedule.cron ? { cron: schedule.cron } : { interval_seconds: schedule.interval_seconds };

export const heartbeatSettingsFromSchedule = (schedule: HeartbeatSchedule): HeartbeatSettings => {
  const base = { standing_agent_id: schedule.standing_agent_id, destination: schedule.destination,
    expected_config_revision: schedule.expected_config_revision, ...timingOf(schedule),
    prompt: schedule.prompt, enabled: schedule.enabled };
  if (schedule.route_model) return { ...base, route_model: schedule.route_model };
  if (schedule.binding) return { ...base, binding: schedule.binding };
  return base;
};
