import { useCallback, useEffect, useRef, useState } from 'react';
import { adminErrorText } from '../admin/adminErrorText';
import type { HostReady } from '../bridge/client';
import type { ComposerOperation } from '../shell/composerTypes';
import type { RecoveryClient } from './recoveryClient';
import type { RecoveryInspectReply } from './recoveryTypes';

interface SemanticSnapshot {
  readonly key: string;
  readonly trigger: string;
  readonly ready: HostReady;
}

export interface RecoveryInspectionProps {
  readonly ready: HostReady | null;
  readonly operations: readonly ComposerOperation[];
  readonly recovery: RecoveryClient;
  readonly pauseAuto: boolean;
}

function terminalSignature(operations: readonly ComposerOperation[]): string {
  return operations
    .filter((operation) => operation.operationId !== null
      && !['requested', 'pending', 'cancelling'].includes(operation.state))
    .map((operation) => `${operation.operationId}:${operation.state}`)
    .sort()
    .join('|');
}

function semanticSnapshot(ready: HostReady | null, operations: readonly ComposerOperation[]): SemanticSnapshot | null {
  if (ready === null || ready.chat_only === true) return null;
  const endpoint = ready.endpoint;
  const attachment = ready.attachment;
  const key = [
    ready.standing_agent_id, ready.conversation_id, ready.conversation_head_id, ready.conversation_generation,
    endpoint?.endpoint_id ?? '',
    attachment?.attachment_id ?? '', attachment?.attachment_revision ?? '',
  ].join('|');
  const signature = terminalSignature(operations);
  return { key, trigger: `${key}::${signature}`, ready };
}

function inspectPayload(snapshot: SemanticSnapshot, attemptOperationId?: string) {
  return {
    conversation_id: snapshot.ready.conversation_id,
    ...(attemptOperationId === undefined ? {} : { attempt_operation_id: attemptOperationId }),
  };
}

/** Coordinates recovery reads with the semantic conversation lifecycle. */
export function useRecoveryInspection({ ready, operations, recovery, pauseAuto }: RecoveryInspectionProps) {
  const [reply, setReplyState] = useState<RecoveryInspectReply | null>(null);
  const [error, setError] = useState<string | null>(null);
  const snapshot = semanticSnapshot(ready, operations);
  const snapshotRef = useRef<SemanticSnapshot | null>(snapshot);
  const previousKeyRef = useRef<string | null>(snapshot?.key ?? null);
  const lifetimeRef = useRef(0);
  const mountedRef = useRef(true);
  const activeRef = useRef<Promise<void> | null>(null);
  const pendingRef = useRef<SemanticSnapshot | null>(null);
  const lastTriggerRef = useRef<string | null>(null);
  const requestRef = useRef(0);
  const invalidationRef = useRef(0);
  const pauseRef = useRef(pauseAuto);
  const recoveryRef = useRef(recovery);
  const startAutoRef = useRef<(snapshot: SemanticSnapshot) => void>(() => undefined);
  snapshotRef.current = snapshot;
  pauseRef.current = pauseAuto;
  recoveryRef.current = recovery;

  const discardPendingInspections = useCallback(() => {
    invalidationRef.current += 1;
    requestRef.current += 1;
    pendingRef.current = null;
  }, []);

  const issue = useCallback(async (target: SemanticSnapshot, attemptOperationId: string | undefined, lifetime: number) => {
    const requestID = ++requestRef.current;
    try {
      const next = await recoveryRef.current.inspect(inspectPayload(target, attemptOperationId));
      const current = mountedRef.current && snapshotRef.current?.key === target.key
        && lifetimeRef.current === lifetime && requestRef.current === requestID;
      if (!current) return null;
      setReplyState(next);
      setError(next.error?.message ?? null);
      return next;
    } catch (cause: unknown) {
      const current = mountedRef.current && snapshotRef.current?.key === target.key
        && lifetimeRef.current === lifetime && requestRef.current === requestID;
      if (!current) return null;
      throw cause;
    }
  }, []);

  const ownRequest = useCallback(<T,>(request: Promise<T>): Promise<T> => {
    const tracked = request.then(() => undefined, () => undefined);
    activeRef.current = tracked;
    void tracked.then(() => {
      if (activeRef.current !== tracked) return;
      activeRef.current = null;
      const pending = pendingRef.current;
      const current = snapshotRef.current;
      if (!pauseRef.current && mountedRef.current && pending !== null && current !== null
        && pending.trigger === current.trigger && pending.trigger !== lastTriggerRef.current) {
        pendingRef.current = null;
        startAutoRef.current(current);
      }
    });
    return request;
  }, []);

  const startAuto = useCallback((initial: SemanticSnapshot) => {
    if (activeRef.current !== null) { pendingRef.current = initial; return; }
    const run = (async () => {
      let target: SemanticSnapshot | null = initial;
      while (target !== null && mountedRef.current) {
        lastTriggerRef.current = target.trigger;
        const lifetime = lifetimeRef.current;
        try {
          await issue(target, undefined, lifetime);
        } catch (cause: unknown) {
          const message = adminErrorText(cause, 'Recovery inspection failed.');
          if (mountedRef.current && snapshotRef.current?.key === target.key
            && lifetimeRef.current === lifetime) setError(message);
        }
        const pending: SemanticSnapshot | null = pendingRef.current?.trigger === target.trigger
          && lifetimeRef.current === lifetime ? null : pendingRef.current;
        pendingRef.current = null;
        const current = snapshotRef.current;
        if (pauseRef.current || pending === null || current === null || pending.trigger !== current.trigger) break;
        target = pending;
      }
    })();
    activeRef.current = run;
    void run.then(() => {
      if (activeRef.current === run) activeRef.current = null;
    });
  }, [issue]);
  startAutoRef.current = startAuto;

  useEffect(() => {
    const key = snapshot?.key ?? null;
    if (key !== previousKeyRef.current) {
      previousKeyRef.current = key;
      lifetimeRef.current += 1;
      lastTriggerRef.current = null;
      setReplyState(null);
      setError(null);
      pendingRef.current = snapshot;
    }
    if (snapshot === null) return;
    if (pauseAuto) { pendingRef.current = snapshot; return; }
    if (lastTriggerRef.current === snapshot.trigger) return;
    pendingRef.current = null;
    startAuto(snapshot);
  }, [pauseAuto, snapshot?.key, snapshot?.trigger, startAuto]);

  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; lifetimeRef.current += 1; lastTriggerRef.current = null; };
  }, []);

  const inspect = useCallback(async (attemptOperationId?: string): Promise<RecoveryInspectReply | null> => {
    const target = snapshotRef.current;
    if (target === null) return null;
    const lifetime = lifetimeRef.current;
    const invalidation = invalidationRef.current;
    pendingRef.current = null;
    while (activeRef.current !== null) await activeRef.current;
    const current = snapshotRef.current;
    if (!mountedRef.current || current === null || current.key !== target.key
      || lifetimeRef.current !== lifetime || invalidationRef.current !== invalidation) return null;
    return await ownRequest(issue(current, attemptOperationId, lifetime));
  }, [issue, ownRequest]);

  const waitForIdle = useCallback(async () => {
    while (activeRef.current !== null) await activeRef.current;
  }, []);

  const captureContext = useCallback(() => {
    const current = snapshotRef.current;
    return current === null ? null : { key: current.key, lifetime: lifetimeRef.current };
  }, []);
  const isCurrentContext = useCallback((context: { key: string; lifetime: number } | null) =>
    context !== null && mountedRef.current && snapshotRef.current?.key === context.key
      && lifetimeRef.current === context.lifetime, []);

  return {
    reply, setReply: setReplyState, error, setError, inspect, waitForIdle, discardPendingInspections,
    coordinateKey: snapshot?.key ?? null, captureContext, isCurrentContext,
  };
}
