import {
  DAGControlSchema, DAGCreateSchema, DAGHoldMutationSchema, DAGHoldRulingSchema, DAGLogExportSchema, DAGLogExportedSchema,
  DAGMutationSchema, DAGQuerySchema, DAGSnapshotSchema,
} from './generated/dag.gen';
import type {
  DAGCreateCommand, DAGHoldMutation, DAGHoldRulingCommand, DAGLogExportCommand, DAGLogExportReceipt, DAGMutation, DAGQuery,
  DAGRunStopCommand, DAGSnapshot, DAGTaskCommand,
} from './generated/dag.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface DAGClient {
  readonly stopDAGRun: (command: DAGRunStopCommand) => Promise<DAGMutation>;
  readonly queryDAG: (query: DAGQuery) => Promise<DAGSnapshot>;
  readonly createDAG: (command: DAGCreateCommand) => Promise<DAGMutation>;
  readonly controlDAG: (command: DAGTaskCommand) => Promise<DAGMutation>;
  readonly ruleDAGHold: (command: DAGHoldRulingCommand) => Promise<DAGHoldMutation>;
  readonly exportDAGLog: (command: DAGLogExportCommand) => Promise<DAGLogExportReceipt>;
}

// Replies come from Gormlin's own host and are typed by the generated wire layer
// (go run ./tools/wiregen), so they are not re-validated here. The checks below
// only refuse a command the host would refuse anyway, before it is sent.
function checkTaskCommand(command: DAGTaskCommand): void {
  const hasNative = command.native_abandon_receipt_id !== undefined;
  const hasOrdinary = command.orphan_release_receipt_id !== undefined;
  const hasUnknown = command.acknowledge_unknown_outcome !== undefined || hasNative || hasOrdinary || command.expected_source_operation_id !== undefined;
  if (!hasUnknown) return;
  if (command.action !== 'retry' || command.acknowledge_unknown_outcome !== true || !command.expected_source_operation_id || hasNative === hasOrdinary) {
    throw new Error('Unknown-outcome retry requires retry action, one exact source receipt, source operation, and explicit acknowledgement.');
  }
  if (hasNative && !command.native_abandon_receipt_id) throw new Error('Native abandonment retry requires its exact receipt.');
  if (hasOrdinary && !command.orphan_release_receipt_id) throw new Error('Ordinary owner-loss retry requires its exact release receipt.');
}

export function dagRequests(request: Request): DAGClient {
  return {
    async stopDAGRun(command) {
      if (command.action !== 'stop_run' || !command.command_id || !command.run_id || !Number.isSafeInteger(command.expected_run_revision) || command.expected_run_revision < 1) {
        throw new Error('Run Stop requires the exact selected run revision.');
      }
      return (await request('command', DAGControlSchema, { ...command }, [DAGMutationSchema], 30_000)) as DAGMutation;
    },
    async queryDAG(query) { return (await request('query', DAGQuerySchema, { ...query }, [DAGSnapshotSchema], 30_000)) as DAGSnapshot; },
    async createDAG(command) { return (await request('command', DAGCreateSchema, { ...command }, [DAGMutationSchema], 30_000)) as DAGMutation; },
    async controlDAG(command) {
      checkTaskCommand(command);
      return (await request('command', DAGControlSchema, { ...command }, [DAGMutationSchema], 30_000)) as DAGMutation;
    },
    async ruleDAGHold(command) { return (await request('command', DAGHoldRulingSchema, { ...command }, [DAGHoldMutationSchema], 30_000)) as DAGHoldMutation; },
    async exportDAGLog(command) {
      if (!command.command_id || !command.run_id) throw new Error('Transition-log export requires a command and a run.');
      return (await request('command', DAGLogExportSchema, { ...command }, [DAGLogExportedSchema], 30_000)) as DAGLogExportReceipt;
    },
  };
}
