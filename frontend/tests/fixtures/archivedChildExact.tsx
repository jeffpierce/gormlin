import { renderToStaticMarkup } from 'react-dom/server.browser';
import { BoardArchived } from '../../src/control-plane/BoardArchived';
import type { useArchivedJobs } from '../../src/control-plane/useArchivedJobs';

export function renderExactChildReview() {
  const archived = { open: true, page: { jobs: [], total: 502, total_exact: true, has_more: true, next_cursor: 'next', orphan_sidecars: [], orphan_total: 0 }, loading: false, loadingMore: false, load: async () => {}, loadMore: async () => {}, error: '', busy: new Set(), rowErrors: {},
    review: { id: 'older-child', kind: 'child', title: 'Older child', state: 'done', cause: '', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z', owner_conversation_id: 'parent', delivery_review: 'Child result delivery is unconfirmed.' },
    reviewError: '', reviewLoading: false, reviewChild: async () => {}, toggle: () => {}, changed: () => {}, retry: () => {}, unarchive: async () => {}, remove: async () => {} } as unknown as ReturnType<typeof useArchivedJobs>;
  return renderToStaticMarkup(<BoardArchived archived={archived} onOpenConversation={async () => {}} />);
}
