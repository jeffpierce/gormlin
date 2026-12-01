import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { isHostArtifactId } from '../shell/artifactResultParse';
import { artifactImageSrc } from '../shell/transcriptToolResultParsing';
import type { ArtifactClient, ArtifactPreview, ArtifactReceipt } from './artifactTypes';

/**
 * An older artifact result carried the document's own content (and no id). The host's preview is asked first when the
 * receipt names a host record; if it cannot answer (or the receipt is only a stand-in), the content in hand is drawn
 * instead, in the same sandbox. With neither content nor a record, the stored object is drawn from its address, which
 * needs only the digest. The log says which path was used.
 */
export function withLegacyContent(client: ArtifactClient, legacy: ArtifactReceipt, content: string | undefined): ArtifactClient {
  const fromHand = async (receipt: ArtifactReceipt, cause: string): Promise<ArtifactPreview> => {
    reportActiveUIEvent({ level: 'debug', event: 'artifact.legacy_content', surface: 'chat', cause,
      fields: { id: receipt.id, version: receipt.version, family: receipt.family, size: receipt.size, have_content: content !== undefined } });
    if (receipt.family === 'markdown') {
      if (content !== undefined) return { kind: 'text', text: content, truncated: false, language: '' };
      const response = await fetch(artifactImageSrc(receipt.uri));
      if (!response.ok) throw new Error(`http_${response.status}`);
      return { kind: 'text', text: await response.text(), truncated: false, language: '' };
    }
    return content !== undefined ? { kind: 'object', uri: receipt.uri, source: content } : { kind: 'object', uri: receipt.uri };
  };
  return {
    ...client,
    async preview(receipt, options) {
      if (receipt.id !== legacy.id || receipt.version !== legacy.version) return client.preview(receipt, options);
      if (!isHostArtifactId(receipt.id)) return fromHand(receipt, 'no_host_record');
      try { return await client.preview(receipt, options); }
      catch (cause) { return fromHand(receipt, cause instanceof Error ? cause.message || cause.name : 'host_preview_unavailable'); }
    },
  };
}
