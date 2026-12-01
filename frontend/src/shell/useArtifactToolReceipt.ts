import { useEffect, useState } from 'react';
import type { ArtifactClient, ArtifactReceipt } from '../artifacts/artifactTypes';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { reportRenderFailure } from '../artifacts/artifactFailureGate';
import { isHostArtifactId } from './artifactResultParse';
import type { ArtifactToolResult } from './artifactResultParse';

export interface ToolReceipt {
  /** The host's record when it was found; otherwise the result's own (a legacy stand-in) or null while it is read. */
  readonly receipt: ArtifactReceipt | null;
  /** The record could not be found and the result had nothing to draw from. */
  readonly unreadable: boolean;
}

/** An older result has no id, so its record is found by digest and version among the artifacts of its conversation. */
export async function findByDigest(client: ArtifactClient, conversation: string, digest: string, version: number): Promise<ArtifactReceipt> {
  const rows = await client.list(conversation === '' ? {} : { conversation });
  const found = rows.find((row) => row.digest === digest && row.version === version);
  if (!found) throw new Error('artifact_record_missing');
  return found;
}

/**
 * The receipt a tool result's card draws. A new receipt is used as is. A shortened result is read back by id, or by
 * digest for an older one; an older result that carried its content is upgraded to the host's record the same way and
 * keeps its content as the fallback. When the record is gone the card still draws from what the result held, and the
 * log says why the host was not used (debug: it is an expected state for old artifacts).
 */
export function useArtifactToolReceipt(result: ArtifactToolResult, client: ArtifactClient | undefined): ToolReceipt {
  const standIn = result.kind === 'ref' ? result.fallback : result.receipt;
  const needsLookup = result.kind === 'ref' || (result.kind === 'legacy' && !isHostArtifactId(result.receipt.id));
  const id = result.kind === 'ref' ? result.id : '';
  const digest = result.kind === 'ref' ? result.digest : result.receipt.digest;
  const version = result.kind === 'ref' ? result.version : result.receipt.version;
  const conversation = result.kind === 'ref' ? result.conversation : result.receipt.conversation;
  const [state, setState] = useState<{ key: string; receipt: ArtifactReceipt | null; unreadable: boolean }>({ key: '', receipt: null, unreadable: false });
  const key = `${id}|${digest}|${version}|${conversation}`;
  useEffect(() => {
    if (!client || !needsLookup) return undefined;
    let active = true;
    const lookup = id !== '' ? client.read(id, version) : findByDigest(client, conversation, digest, version);
    void lookup.then((receipt) => { if (active) setState({ key, receipt, unreadable: false }); }).catch((cause: unknown) => {
      if (!active) return;
      const reason = cause instanceof Error ? cause.message || cause.name : 'receipt_read_failed';
      if (standIn !== null) {
        reportActiveUIEvent({ level: 'debug', event: 'artifact.record_missing', surface: 'chat', cause: reason, fields: { id: id || standIn.id, version, family: standIn.family, size: standIn.size } });
        setState({ key, receipt: null, unreadable: false });
        return;
      }
      setState({ key, receipt: null, unreadable: true });
      reportRenderFailure(reason, 'chat', { id: id || 'unknown', version, family: 'unknown', size: 0, digest: digest || 'unavailable', surface: 'chat' });
    });
    return () => { active = false; };
  }, [client, needsLookup, key]);
  if (!needsLookup) return { receipt: standIn, unreadable: false };
  const mine = state.key === key ? state : null;
  if (mine?.receipt) return { receipt: mine.receipt, unreadable: false };
  if (mine && standIn !== null) return { receipt: standIn, unreadable: false };
  return { receipt: null, unreadable: mine?.unreadable === true };
}
