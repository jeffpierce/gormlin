import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ActiveWorkItem } from '../bridge/generated/globalWork.gen';
import type { StateTopic } from '../bridge/generated/stateChanged.gen';
import { createPushedReadController, subscribeStateTopic, type PushedReadController, type ReadGuard } from '../bridge/stateTopic';
import type { WorkerRosterRow } from '../bridge/workerRosterClient';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { readFailureCause, reportBoardReadFailure, reportBoardReadRecovered } from './boardReadFailure';
import { readBoardRoster } from './boardWorkReads';

/**
 * Pushes the rest of the Board reads on that never change a Child agents row by themselves: global_work fires for every
 * transcript line and journal frame anywhere, heartbeat and onboarding.local belong to other lists. Re-reading every roster
 * page on each of them was ~1 read a second with the Board open, each page reading the title of 50 children
 * (gormlin_bugs:288). They are counted and logged as kept, not read.
 */
const keptTopics: readonly StateTopic[] = ['global_work', 'heartbeat', 'onboarding.local'];
/** A run of kept pushes is logged once a minute at most, as counts per topic. */
const keptLogMs = 60_000;

/** What of the host's active work a roster row shows (worker_roster_missing.go observeRosterActivity): which operation, on which
 * conversation, in which state, and its provider wait. A change here is a child starting, waiting or ending. */
const operationsKey = (operations: readonly ActiveWorkItem[]) => operations
  .map((op) => `${op.operation_id}|${op.conversation_id}|${op.state}|${op.provider_wait?.reason ?? ''}|${op.provider_wait?.until ?? ''}`)
  .sort().join('\n');

/**
 * The Board's Child agents roster. Every page is read again only when something that can change a row happened: a jobs push
 * (a child's admission, result, stop or assignment job was written, or the host finished loading the list), a change in the
 * host's active operations (a child started, changed state or ended), a reconnect, or an explicit refresh (refresh(reason)).
 * Otherwise the rows already shown stay. Each read logs board.roster.refresh decision=reread with what caused it and how many
 * pushes were kept since the last read; a long run of kept pushes logs decision=kept.
 */
export function useBoardRoster(client: HostClient, active: boolean, operations: readonly ActiveWorkItem[]) {
  const [roster, setRoster] = useState<readonly WorkerRosterRow[]>([]);
  // The host's plain-words note while it is still loading the child agents after start; empty once it has them.
  const [rosterLoading, setRosterLoading] = useState('');
  const controller = useRef<PushedReadController>();
  const causes = useRef(new Set<string>());
  const kept = useRef<Record<string, number>>({});
  const keptSince = useRef(Date.now());

  const read = useCallback(async (guard: ReadGuard) => {
    const topic = [...causes.current].join(',') || 'host_ready';
    causes.current = new Set();
    const keptCounts = kept.current;
    kept.current = {}; keptSince.current = Date.now();
    reportActiveUIEvent({ level: 'debug', event: 'board.roster.refresh', surface: 'board', fields: { decision: 'reread', topic, ...keptFields(keptCounts) } });
    try {
      const result = await readBoardRoster(client);
      if (!guard.isCurrent()) return;
      setRosterLoading(result.loadingNote);
      // A loading answer carries what the host already had: it never replaces rows the Board already shows. The host pushes when the read finishes.
      setRoster((shown) => (result.loadingNote && shown.length > 0 ? shown : result.rows));
      reportBoardReadRecovered('roster');
    } catch (cause) {
      // The last good rows stay; the failure is logged once per cause and the read repeats on the next push that can change a row.
      if (guard.isCurrent()) reportBoardReadFailure('roster', readFailureCause(cause));
    }
  }, [client]);

  useEffect(() => {
    if (!active) return undefined;
    causes.current.add('initial');
    const reader = createPushedReadController(client, [], read, { minGapMs: 1000 });
    controller.current = reader;
    const stopJobs = subscribeStateTopic(client, 'jobs', (_scope, reason) => {
      causes.current.add(reason === 'gap' ? 'jobs_gap' : 'jobs');
      void reader.refresh().catch(() => undefined);
    });
    const stopKept = keptTopics.map((topic) => subscribeStateTopic(client, topic, () => {
      kept.current[topic] = (kept.current[topic] ?? 0) + 1;
      if (Date.now() - keptSince.current < keptLogMs) return;
      reportActiveUIEvent({ level: 'debug', event: 'board.roster.refresh', surface: 'board', fields: { decision: 'kept', topic: 'none', ...keptFields(kept.current) } });
      kept.current = {}; keptSince.current = Date.now();
    }));
    return () => {
      stopJobs(); for (const stop of stopKept) stop();
      reader.dispose();
      causes.current = new Set(); // what a disposed reader never read is not why the next one reads
      if (controller.current === reader) controller.current = undefined;
    };
  }, [active, client, read]);

  const opsKey = useMemo(() => operationsKey(operations), [operations]);
  const lastOps = useRef(opsKey);
  useEffect(() => {
    if (lastOps.current === opsKey) return;
    lastOps.current = opsKey;
    if (!active) return; // the read made when the Board opens covers it
    causes.current.add('operations');
    void controller.current?.refresh().catch(() => undefined);
  }, [active, opsKey]);

  /** Read every page again now (after the operator stopped a child, say); resolves when the read has run, failed or not. */
  const refresh = useCallback(async (reason: string) => {
    const reader = controller.current;
    if (!reader) return;
    causes.current.add(reason);
    await reader.refresh().catch(() => undefined);
  }, []);

  return { roster, rosterLoading, refresh };
}

function keptFields(counts: Readonly<Record<string, number>>): Record<string, number> {
  const fields: Record<string, number> = {};
  for (const topic of keptTopics) fields[`kept_${topic.replace('.', '_')}`] = counts[topic] ?? 0;
  return fields;
}
