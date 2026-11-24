import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGSnapshot } from '../bridge/generated/dag.gen';
import { adminErrorText } from '../admin/adminErrorText';
import { createPushedReadController, type PushedReadController } from '../bridge/stateTopic';
import { observeJobsDetail, type ListReceipt } from '../jobs/jobsListTiming';

type RunDetail = { readonly id: string; readonly run?: DAGSnapshot['run']; readonly error?: string };

export function useAdminRunDetail(client: HostClient, runId: string, visible: boolean, painted: ListReceipt | null, listFailed: boolean) {
  const [detail, setDetail] = useState<RunDetail | null>(null);
  const target = visible && (painted || listFailed) ? runId : '';
  const receipt = useRef(painted);
  receipt.current = painted;
  const owner = useRef<PushedReadController | null>(null);
  useLayoutEffect(() => {
    if (!target) return;
    const reader = createPushedReadController(client, 'dag', async (guard) => {
      try {
        const paintedPage = receipt.current;
        const result = await client.queryDAG({ run_id: target, limit: 1, hold_limit: 1 },
          paintedPage ? observeJobsDetail(paintedPage, target) : undefined);
        guard.check();
        if (result.run?.run_id !== target) throw new Error('The host did not return the selected run.');
        setDetail({ id: target, run: result.run });
      } catch (failure) {
        if (guard.isCurrent()) setDetail(previous => ({ id: target, run: previous?.id === target ? previous.run : undefined,
          error: adminErrorText(failure, 'The host could not read the selected run.') }));
      }
    }, { minGapMs: 500 });
    owner.current = reader;
    return () => { reader.dispose(); owner.current = null; };
  }, [client, target]);
  const refresh = useCallback(() => { void owner.current?.refresh().catch(() => undefined); }, []);
  return { detail: detail?.id === runId ? detail : null, refresh };
}
