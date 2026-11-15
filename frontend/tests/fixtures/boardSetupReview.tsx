import { renderToStaticMarkup } from 'react-dom/server';
import type { OllamaSetupJob } from '../../src/bridge/onboardingLocalClient';
import { BoardSetupReview } from '../../src/control-plane/BoardSetupReview';
import { BoardArchived } from '../../src/control-plane/BoardArchived';
import { setupJobRow } from '../../src/control-plane/boardWork';
import type { useArchivedJobs } from '../../src/control-plane/useArchivedJobs';

const base: OllamaSetupJob = {
  job_id: 'setup-id', operation_id: 'operation', setup_action: 'install', job_state: 'interrupted',
  effect_phase: 'pull', effect_state: 'completed', effect_acknowledged: false, cleanup_unconfirmed: false,
  blocks_current_action: true, cancel_requested: false, persistence_in_flight: false,
  created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-02T00:00:00Z', archived: false, version: 'version',
  operation: { operation_id: 'operation', kind: 'embedding_setup', model: 'embed', endpoint: 'localhost', status: 'interrupted',
    completed: 1, total: 2, config_revision: 1, observed_at: '2026-01-01T00:00:00Z' },
};

export function boardSetup(overrides: Partial<OllamaSetupJob> = {}, flags: { busy?: boolean; stale?: boolean; error?: string } = {}) {
  const job = { ...base, ...overrides };
  let calls = 0;
  const html = renderToStaticMarkup(<BoardSetupReview job={job} busy={flags.busy ?? false} stale={flags.stale} error={flags.error} onAcknowledge={() => { calls++; }} />);
  return { html, row: setupJobRow(job), calls };
}

export function archivedSetup() {
  const job = { ...base, archived: true };
  const archived = { open: true, page: { jobs: [{ id: job.job_id, kind: 'embedding_setup', title: 'Setup', state: 'interrupted', cause: '',
    created_at: job.created_at, updated_at: job.updated_at, owner_conversation_id: '', delivery_review: '' }], total: 1, total_exact: true },
    loading: false, busy: new Set<string>(), rowErrors: {}, toggle() {}, reviewChild: async () => {}, unarchive: async () => {}, remove: async () => {} } as unknown as ReturnType<typeof useArchivedJobs>;
  return renderToStaticMarkup(<BoardArchived archived={archived} onOpenConversation={async () => {}} setupJobs={[job]} setupIsCurrent={() => true} onAcknowledgeSetup={() => {}} />);
}
