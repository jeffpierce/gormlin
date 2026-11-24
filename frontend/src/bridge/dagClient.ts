import {
  DAGControlSchema, DAGCreateSchema, DAGHoldMutationSchema, DAGHoldRulingSchema, DAGLogExportSchema, DAGLogExportedSchema,
  DAGMutationSchema, DAGQuerySchema, DAGSnapshotSchema, DAGRunSummariesQuerySchema, DAGRunSummariesPageSchema,
} from './generated/dag.gen';
import type {
  DAGCreateCommand, DAGHoldMutation, DAGHoldRulingCommand, DAGLogExportCommand, DAGLogExportReceipt, DAGMutation, DAGQuery,
  DAGRunStopCommand, DAGSnapshot, DAGTaskCommand, DAGRunSummariesPage, DAGRunSummariesQuery,
} from './generated/dag.gen';

import type { ClientRequest } from './clientRequests';

export interface DAGClient {
  readonly stopDAGRun: (command: DAGRunStopCommand) => Promise<DAGMutation>;
  readonly queryDAGRunSummaries: (query: DAGRunSummariesQuery, observeCorrelation?: (id: string) => void) => Promise<DAGRunSummariesPage>;
  readonly queryDAG: (query: DAGQuery, observeCorrelation?: (id: string) => void) => Promise<DAGSnapshot>;
  readonly createDAG: (command: DAGCreateCommand) => Promise<DAGMutation>;
  readonly controlDAG: (command: DAGTaskCommand) => Promise<DAGMutation>;
  readonly ruleDAGHold: (command: DAGHoldRulingCommand) => Promise<DAGHoldMutation>;
  readonly exportDAGLog: (command: DAGLogExportCommand) => Promise<DAGLogExportReceipt>;
}

export function dagRequests(request: ClientRequest): DAGClient {
  return {
    async stopDAGRun(command) {
      // Stop acts on the run by id alone: no revision to match, and pressing it again is a success.
      if (command.action !== 'stop_run' || !command.command_id || !command.run_id) throw new Error('Run Stop needs a command id and a run.');
      return (await request('command', DAGControlSchema, { ...command }, [DAGMutationSchema], 30_000)) as DAGMutation;
    },
    async queryDAGRunSummaries(query, observeCorrelation) { return (await request('query', DAGRunSummariesQuerySchema, { ...query }, [DAGRunSummariesPageSchema], 15_000, observeCorrelation)) as DAGRunSummariesPage; },
    async queryDAG(query, observeCorrelation) { return (await request('query', DAGQuerySchema, { ...query }, [DAGSnapshotSchema], 30_000, observeCorrelation)) as DAGSnapshot; },
    async createDAG(command) { return (await request('command', DAGCreateSchema, { ...command }, [DAGMutationSchema], 30_000)) as DAGMutation; },
    async controlDAG(command) {
      return (await request('command', DAGControlSchema, { ...command }, [DAGMutationSchema], 30_000)) as DAGMutation;
    },
    async ruleDAGHold(command) { return (await request('command', DAGHoldRulingSchema, { ...command }, [DAGHoldMutationSchema], 30_000)) as DAGHoldMutation; },
    async exportDAGLog(command) {
      if (!command.command_id || !command.run_id) throw new Error('Transition-log export requires a command and a run.');
      return (await request('command', DAGLogExportSchema, { ...command }, [DAGLogExportedSchema], 30_000)) as DAGLogExportReceipt;
    },
  };
}
