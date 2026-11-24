import { useEffect, useMemo, useState } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

export type JobsPanelName = 'admin_runs' | 'command_jobs' | 'stage_jobs';
const surfaceFor = (panel: JobsPanelName) => panel === 'stage_jobs' ? 'jobs' : 'admin';
type OpenPanel = { readonly panel: JobsPanelName; readonly openedAt: number; firstRequest: boolean; firstPaint: boolean };
type ListRequest = { readonly open: OpenPanel; readonly startedAt: number; readonly cursor: string | number | null;
  readonly observeCorrelation: (id: string) => void; readonly correlationId: () => string };
export type ListReceipt = { readonly request: ListRequest; readonly receivedAt: number; readonly rows: number };

export function useJobsPanelOpen(panel: JobsPanelName, visible: boolean): OpenPanel | null {
  const open = useMemo(() => visible ? { panel, openedAt: performance.now(), firstRequest: true, firstPaint: true } : null, [panel, visible]);
  useEffect(() => {
    if (open) reportActiveUIEvent({ level: 'info', event: 'jobs.list.open', surface: surfaceFor(panel),
      fields: { panel, opened_at_ms: Math.round(open.openedAt) } });
  }, [open, panel]);
  return open;
}

export function startJobsListRequest(open: OpenPanel, cursor?: string | number): ListRequest {
  const startedAt = performance.now();
  const page = cursor ?? null;
  let correlation = '';
  return {
    open, startedAt, cursor: page,
    observeCorrelation(id) {
      correlation = id;
      reportActiveUIEvent({ level: open.firstRequest ? 'info' : 'debug', event: 'jobs.list.request', surface: surfaceFor(open.panel),
        fields: { panel: open.panel, correlation_id: id, cursor: page, opened_at_ms: Math.round(open.openedAt),
          open_ms: Math.round(startedAt - open.openedAt) } });
      open.firstRequest = false;
    },
    correlationId: () => correlation,
  };
}

export function jobsListReadFailed(request: ListRequest, failure: unknown, stale: boolean): void {
  const code = typeof failure === 'object' && failure !== null && 'code' in failure && typeof failure.code === 'string'
    ? failure.code : 'read_failed';
  reportActiveUIEvent({ level: 'debug', event: 'jobs.list.read_failed', surface: surfaceFor(request.open.panel), cause: code,
    fields: { panel: request.open.panel, correlation_id: request.correlationId(), cursor: request.cursor,
      request_ms: Math.round(performance.now() - request.startedAt), outcome: stale ? 'stale' : 'unavailable' } });
}

export function observeJobsDetail(receipt: ListReceipt, selected: string): (id: string) => void {
  return correlationId => reportActiveUIEvent({ level: 'debug', event: 'jobs.detail.request', surface: surfaceFor(receipt.request.open.panel),
    fields: { panel: receipt.request.open.panel, correlation_id: correlationId, list_correlation_id: receipt.request.correlationId(),
      selected_id: selected, reply_to_detail_ms: Math.round(performance.now() - receipt.receivedAt) } });
}

/** A receipt counts only after React committed the matching page and a frame had a chance to draw it. */
export function useJobsListPaint(open: OpenPanel | null, receipt: ListReceipt | null): ListReceipt | null {
  const [painted, setPainted] = useState<ListReceipt | null>(null);
  useEffect(() => {
    if (!open || !receipt || receipt.request.open !== open) return;
    let second = 0;
    const first = requestAnimationFrame(() => {
      second = requestAnimationFrame(() => {
        const now = performance.now();
        const { request, receivedAt, rows } = receipt;
        reportActiveUIEvent({ level: open.firstPaint ? 'info' : 'debug',
          event: open.firstPaint ? 'jobs.list.first_paint' : 'jobs.list.page_paint', surface: surfaceFor(open.panel),
          fields: { panel: open.panel, correlation_id: request.correlationId(), cursor: request.cursor, rows,
            opened_at_ms: Math.round(open.openedAt), open_ms: Math.round(now - open.openedAt),
            request_ms: Math.round(receivedAt - request.startedAt), reply_to_paint_ms: Math.round(now - receivedAt) } });
        open.firstPaint = false;
        setPainted(receipt);
      });
    });
    return () => { cancelAnimationFrame(first); cancelAnimationFrame(second); };
  }, [open, receipt]);
  return painted?.request.open === open ? painted : null;
}
