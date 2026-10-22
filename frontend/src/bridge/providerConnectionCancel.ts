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
  const applied = x.status === 'applied';
  if (x.schema_version !== schema || x.command_id !== commandID
    || !['requested', 'not_running', 'applied'].includes(String(x.status))
    || (applied ? typeof x.receipt_id !== 'string' || !x.receipt_id
      || !Number.isSafeInteger(x.resulting_revision) || Number(x.resulting_revision) < 1
      : x.receipt_id !== undefined || x.resulting_revision !== undefined)) {
    throw new Error('The host did not confirm this exact connection cancellation.');
  }
  return x as unknown as ProviderConnectionCancelReply;
}
export function connectionCancelLine(reply: ProviderConnectionCancelReply): string {
  return reply.status === 'applied' ? 'This connection already committed and is preserved.'
    : reply.status === 'requested' ? 'Cancellation requested. A connection that already committed is preserved.'
      : 'No connection work is running for this command. Its last outcome can still be reconciled.';
}
