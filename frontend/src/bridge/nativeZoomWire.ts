import { Schema } from './schemaNames';

export type ShellZoomAction = 'observe' | 'in' | 'out' | 'reset' | 'restore';

export interface ShellZoomRequest {
  readonly action: ShellZoomAction;
  readonly level?: number;
}

export interface ShellZoomReply {
  readonly schema_version: typeof Schema.ShellZoom;
  readonly action: ShellZoomAction;
  readonly outcome: 'observed' | 'applied';
  readonly level: number;
  readonly default_level: number;
  readonly factor: number;
  readonly projection_epoch: string;
}
