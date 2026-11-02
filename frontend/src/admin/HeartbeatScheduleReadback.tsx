import type { HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';

export function HeartbeatScheduleReadback({ schedule }: { readonly schedule: HeartbeatSchedule }) {
  const legacy = schedule.binding?.model_binding_id ? `${schedule.binding.vendor_model_id} · route ${schedule.binding.route_instance_id} (legacy)` : 'none';
  return <p className="heartbeat__identity">Conversation {schedule.destination.conversation_id}<br />Saved route provenance: {schedule.route_model ? `${schedule.route_model.vendor_model_id} · route ${schedule.route_model.route_instance_id}` : legacy}</p>;
}

export function HeartbeatScheduleHeader() {
  return <header><h3>Heartbeats</h3><p>Give this agent a recurring instruction. The schedule stays with its agent and conversation; when the inbox starts a provider turn, that turn uses the conversation’s current model and account selection.</p></header>;
}
