import { Schema } from './schemaNames';

export type UIEventLevel = 'debug' | 'info' | 'warn' | 'error';
export type UISurface = 'chat' | 'board' | 'jobs' | 'teams' | 'browser' | 'admin' | 'shell' | 'onboarding';
export interface UIEventInput {
  readonly level: UIEventLevel;
  readonly event: string;
  readonly surface?: UISurface;
  readonly operation_id?: string;
  readonly conversation_id?: string;
  readonly cause?: string;
  readonly fields?: Readonly<Record<string, string | number | boolean | null>>;
}
export interface UIEventReply {}
export const UI_EVENT_SCHEMA = Schema.UIEvent;
