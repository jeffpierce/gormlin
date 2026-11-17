import { renderToStaticMarkup } from 'react-dom/server.browser';
import { BoardArchived } from '../../src/control-plane/BoardArchived';
import type { useArchivedJobs } from '../../src/control-plane/useArchivedJobs';

export function renderArchivedPageReview(loadingMore = false, setup = false) {
  const archived = {
    open: true,
    page: {
      jobs: [{ id: 'verified-child', kind: 'child', title: 'Verified child', state: 'done', cause: '', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z', owner_conversation_id: 'parent', delivery_review: 'Delivery remains unconfirmed.' }, ...(setup ? [{ id: 'setup-id', kind: 'embedding_setup', title: 'Ollama setup', state: 'interrupted', cause: '', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z', owner_conversation_id: '', delivery_review: '' }] : [])],
      total: 42, total_exact: false, has_more: true, next_cursor: 'next',
      orphan_sidecars: [{ id: 'orphan-files', paths: ['orphan.log'] }], orphan_total: 1,
    },
    loading: false, loadingMore, load: async () => {}, loadMore: async () => {},
    error: 'More archived jobs could not be read: temporary failure', busy: new Set(), rowErrors: {},
    review: { id: 'older-child', kind: 'child', title: 'Older child', state: 'done', cause: '', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z', owner_conversation_id: 'parent', delivery_review: 'Child result delivery is unconfirmed.' },
    reviewError: '', reviewLoading: false, reviewChild: async () => {}, toggle: () => {}, changed: () => {}, retry: () => {}, unarchive: async () => {}, remove: async () => {},
  } as unknown as ReturnType<typeof useArchivedJobs>;
  const setupJob = { job_id: 'setup-id', operation_id: 'operation', setup_action: 'pull', job_state: 'interrupted', effect_phase: 'pull', effect_state: 'unconfirmed', effect_acknowledged: false, cleanup_unconfirmed: true, blocks_current_action: true, cancel_requested: false, persistence_in_flight: false, created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z', archived: true, version: 'exact-version', operation: { operation_id: 'operation', model: 'example', endpoint: 'localhost', status: 'failed' as const, completed: 0, total: 0, config_revision: 1, observed_at: '2026-01-01T00:00:00Z' } };
  // The Board passes the setup list it last read; this archived setup is in it.
  return renderToStaticMarkup(<BoardArchived archived={archived} onOpenConversation={async () => {}} setupJobs={setup ? [setupJob] : []} setupIsCurrent={(job) => job === setupJob} />);
}
