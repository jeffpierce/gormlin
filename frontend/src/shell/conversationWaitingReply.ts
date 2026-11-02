import type { ConversationFrame } from '../bridge/generated/conversation.gen';
import type { ComposerOperation } from './composerTypes';
import type { ConversationController } from './conversationControllerState';
import type { ComposerModelOption } from './useComposerModelOptions';

export interface WaitingReply {
  readonly operationId: string;
  readonly modelName: string;
  /** Set when a policy ceiling parked this operation and Gormlin awaits the operator's ruling. */
  readonly parkId?: string;
}

type ObjectValue = Record<string, unknown>;
const object = (value: unknown): ObjectValue => typeof value === 'object' && value !== null && !Array.isArray(value)
  ? value as ObjectValue : {};
const string = (value: unknown): string => typeof value === 'string' ? value : '';

function payload(frame: ConversationFrame): ObjectValue {
  const outer = object(frame.payload);
  return outer.payload === undefined ? outer : object(outer.payload);
}

function hasVisibleOutput(frames: readonly ConversationFrame[], operationId: string): boolean {
  return frames.some((frame) => {
    if (frame.operation_id !== operationId) return false;
    if (frame.schema_version === 'gormlin.message.error.v1' || frame.schema_version === 'gormlin.message.result.v1') return true;
    if (frame.schema_version !== 'gormlin.message.stream.v1') return false;
    const event = payload(frame);
    const type = string(event.event_type);
    if (type === 'content.delta' || type === 'reasoning.delta') return true;
    const delta = object(event.delta);
    if (type === 'tool.started') return string(delta.tool_call_id) !== '' && string(delta.name) !== '';
    if (type === 'tool.completed') return string(delta.tool_call_id) !== '' && string(delta.name) !== 'computer_use';
    return false;
  });
}

function displayName(accepted: ObjectValue, options: readonly ComposerModelOption[], fallback: string): string {
  const route = object(accepted.selected_route_model);
  const vendorModelId = string(route.vendor_model_id) || string(object(accepted.selected_binding).vendor_model_id) || fallback;
  const option = options.find((candidate) => {
    const choice = candidate.routeModel;
    return choice !== undefined && choice.vendor_model_id === vendorModelId
      && choice.account_id === string(route.account_id)
      && choice.route_instance_id === string(route.route_instance_id)
      && choice.route_type_id === string(route.route_type_id)
      && choice.route_generation === route.route_generation
      && choice.execution_mode === string(route.execution_mode);
  });
  return option?.label || fallback || vendorModelId || 'model';
}

export function waitingReplyFor(controller: ConversationController | null | undefined,
  operations: readonly ComposerOperation[], modelOptions: readonly ComposerModelOption[]): WaitingReply | null {
  if (controller === null || controller === undefined) return null;
  const pendingIDs = new Set(operations.flatMap((operation) =>
    operation.state === 'pending' && operation.operationId !== null ? [operation.operationId] : []));
  const activeIDs = new Set([
    ...controller.liveOperations.map((operation) => operation.operation_id),
    ...controller.dispatches.filter((dispatch) => dispatch.active).map((dispatch) => dispatch.operation_id),
  ]);
  const acceptedFrames = controller.frameLog.filter((frame) => frame.schema_version === 'gormlin.message.accepted.v1')
    .sort((left, right) => right.conversation_sequence - left.conversation_sequence);
  for (const acceptedFrame of acceptedFrames) {
    const operationId = acceptedFrame.operation_id;
    const recent = acceptedFrame.conversation_sequence > controller.snapshotSequence;
    if (!recent && !pendingIDs.has(operationId) && !activeIDs.has(operationId)) continue;
    const accepted = payload(acceptedFrame);
    if (accepted.state !== 'accepted' || hasVisibleOutput(controller.frameLog, operationId)
      || controller.messages.some((message) => message.role === 'assistant' && message.chronology?.operationId === operationId)) continue;
    const operation = operations.find((candidate) => candidate.operationId === operationId);
    return { operationId, modelName: displayName(accepted, modelOptions, operation?.label ?? 'model') };
  }
  return null;
}
