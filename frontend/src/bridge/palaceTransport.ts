// The request function every Palace client file receives from the bridge.
export type PalaceRequest = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
