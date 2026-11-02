import { Schema } from './schemaNames';

export interface ComputerUseOwner {
  readonly operation_id: string;
  readonly conversation_id: string;
  readonly agent_id: string;
  readonly trace_id?: string;
}

export interface ComputerUseState {
  readonly schema_version: typeof Schema.ComputerUse;
  readonly supported: boolean;
  readonly session_id?: string;
  readonly generation: number;
  readonly status: 'idle' | 'active' | 'stopping' | 'stopped' | 'failed';
  readonly mode: 'automation' | 'pointer' | '';
  readonly owner: ComputerUseOwner;
  readonly target?: string;
  readonly window_id?: string;
  readonly action?: string;
  readonly reason?: string;
  readonly action_count: number;
  readonly can_stop: boolean;
  readonly started_at?: string;
  readonly updated_at: string;
}

export interface ComputerUseStatusReply {
  readonly schema_version: typeof Schema.ComputerUse;
  readonly state: ComputerUseState;
}

