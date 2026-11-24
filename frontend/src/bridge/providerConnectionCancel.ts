/** Same-family cancellation acknowledges a request; it does not promise rollback. */
export interface ProviderConnectionCancelReply {
  readonly schema_version: string;
  readonly command_id: string;
  readonly status: 'requested' | 'not_running' | 'applied';
  readonly receipt_id?: string;
  readonly resulting_revision?: number;
}
export function parseProviderConnectionCancel(value: unknown, schema: string, commandID: string): ProviderConnectionCancelReply {
  const x = value && typeof value === 'object' ? value as Record<string, unknown> : {};
  if (x.schema_version !== schema || x.command_id !== commandID
    || !['requested', 'not_running', 'applied'].includes(String(x.status))) {
    throw new Error('The host did not confirm this exact connection cancellation.');
  }
  return x as unknown as ProviderConnectionCancelReply;
}
export function connectionCancelLine(reply: ProviderConnectionCancelReply): string {
  return reply.status === 'applied' ? 'This connection already committed and is preserved.'
    : reply.status === 'requested' ? 'Cancellation requested. A connection that already committed is preserved.'
      : 'This connection request is no longer running. Check the account list to see whether it was added.';
}
