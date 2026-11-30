// The request function every Palace client file receives from the bridge.
// deadlineMs null arms no reply timer at all (see client.ts).
export type PalaceRequest = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number | null) => Promise<unknown>;
