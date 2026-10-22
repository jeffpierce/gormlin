// Branded opaque wire identities shared by the page bridge.
type Brand<B extends string> = string & { readonly __brand: B };

export type OperationId = Brand<'OperationId'>;
export type TraceId = Brand<'TraceId'>;
export type CommandId = Brand<'CommandId'>;
export type ConversationId = Brand<'ConversationId'>;
export type HeadId = Brand<'HeadId'>;
export type ModelBindingId = Brand<'ModelBindingId'>;
export type CorrelationId = Brand<'CorrelationId'>;
