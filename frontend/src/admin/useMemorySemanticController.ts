import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { PalaceEmbedRequest as PalaceSemanticEmbedCommand, PalaceEmbedReceipt as PalaceSemanticEmbedReceipt, PalaceSemanticPage } from '../bridge/generated/palace.gen';
import type { MemoryBankController } from './useMemoryBankController';

export interface MemorySemanticController {
  readonly text: string; readonly setText: (value: string) => void; readonly page: PalaceSemanticPage | null;
  readonly searching: boolean; readonly searchError: string | null; readonly appliedText: string;
  readonly search: () => void; readonly selectResult: (id: number) => void;
  readonly embedding: boolean; readonly embedError: string | null; readonly embedStatus: string | null;
  readonly pendingEmbed: PalaceSemanticEmbedCommand | null; readonly embed: () => void; readonly retry: () => void;
  readonly crossTargetBusy: boolean;
}

const message = (cause: unknown, fallback: string): string => cause instanceof Error && cause.message ? cause.message : typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : fallback;
const errorCode = (cause: unknown): string => typeof cause === 'object' && cause !== null && 'code' in cause && typeof cause.code === 'string' ? cause.code : '';
const discardPending = (cause: unknown): boolean => errorCode(cause).startsWith('ERR-');
const commandID = (): string => { const id = globalThis.crypto?.randomUUID?.(); if (!id) throw new Error('Secure command IDs are unavailable.'); return id; };

export function useMemorySemanticController(client: HostClient | null, memory: MemoryBankController, enabled: boolean): MemorySemanticController {
  const [text, setText] = useState(''); const [page, setPage] = useState<PalaceSemanticPage | null>(null); const [searching, setSearching] = useState(false); const [searchError, setSearchError] = useState<string | null>(null); const [appliedText, setAppliedText] = useState('');
  const [embedding, setEmbedding] = useState(false); const [embedError, setEmbedError] = useState<string | null>(null); const [embedStatus, setEmbedStatus] = useState<string | null>(null); const [pendingEmbed, setPendingEmbed] = useState<PalaceSemanticEmbedCommand | null>(null);
  const mounted = useRef(true); const searchGeneration = useRef(0); const pendingRef = useRef<PalaceSemanticEmbedCommand | null>(null); const currentDatabase = useRef(memory.database);
  currentDatabase.current = memory.database;
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; searchGeneration.current += 1; }; }, []);
  useEffect(() => { searchGeneration.current += 1; setPage(null); setSearchError(null); setSearching(false); }, [memory.archive, memory.database]);
  const search = useCallback(() => { const database = currentDatabase.current; const query = text.trim(); if (!client || !enabled || !database || !query || pendingRef.current) return; const generation = ++searchGeneration.current; setSearching(true); setSearchError(null); setAppliedText(query); void client.palaceSemanticSearch({ database, text: query, archive: memory.archive, limit: 20 }).then((next) => { if (!mounted.current || generation !== searchGeneration.current || currentDatabase.current !== database || next.database !== database) return; setPage(next); }).catch((cause) => { if (mounted.current && generation === searchGeneration.current) { setPage(null); setSearchError(message(cause, 'Semantic search could not be completed.')); } }).finally(() => { if (mounted.current && generation === searchGeneration.current) setSearching(false); }); }, [client, enabled, memory.archive, text]);
  const selectResult = useCallback((id: number) => { if (!pendingRef.current && !memory.dirty) void memory.selectMemory(id); }, [memory]);
  const runEmbed = useCallback((payload: PalaceSemanticEmbedCommand) => { if (!client || !enabled) return; pendingRef.current = payload; setPendingEmbed(payload); setEmbedding(true); setEmbedError(null); setEmbedStatus(null); void client.palaceSemanticEmbed(payload).then((receipt: PalaceSemanticEmbedReceipt) => { if (!mounted.current) return; pendingRef.current = null; setPendingEmbed(null); searchGeneration.current += 1; setSearching(false); setPage(null); setAppliedText(''); setEmbedStatus(receipt.skip_cause ? `Memory #${receipt.memory_id} kept changing while it was embedded; its newest version is queued for automatic embedding.` : `Embedded memory #${receipt.memory_id} at ${new Date(receipt.saved_at).toLocaleString()}.`); }).catch((cause) => { if (!mounted.current) return; if (discardPending(cause)) { pendingRef.current = null; setPendingEmbed(null); } setEmbedError(message(cause, 'Semantic embedding failed. Retry the same command.')); }).finally(() => { if (mounted.current) setEmbedding(false); }); }, [client, enabled]);
  const embed = useCallback(() => { if (pendingRef.current) { runEmbed(pendingRef.current); return; } if (!client || !enabled || !memory.database || memory.selectedID === null || memory.dirty || embedding) return; runEmbed({ command_id: commandID(), database: memory.database, memory_id: memory.selectedID }); }, [client, enabled, embedding, memory.database, memory.dirty, memory.selectedID, runEmbed]);
  const retry = useCallback(() => { if (pendingRef.current) runEmbed(pendingRef.current); }, [runEmbed]);
  return { text, setText, page, searching, searchError, appliedText, search, selectResult, embedding, embedError, embedStatus, pendingEmbed, embed, retry, crossTargetBusy: embedding || pendingEmbed !== null };
}
