import type { OperationHandle, OperationItem } from './sequence';

/** The caller owns the stream until completion or early iterator return. */
export function withOperationCleanup(handle: OperationHandle, release: () => void): OperationHandle {
  return {
    async *[Symbol.asyncIterator](): AsyncGenerator<OperationItem> {
      try { for await (const item of handle) yield item; }
      finally { release(); }
    },
  };
}
