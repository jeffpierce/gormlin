import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { ArtifactClient, ArtifactPreview, ArtifactReceipt } from './artifactTypes';

/**
 * An older artifact result carried the document's own content. The host's preview is asked first; if it cannot answer
 * (the stored copy is gone, the host is older), the content in hand is drawn instead, in the same sandbox, and the
 * log says which path was used.
 */
export function withLegacyContent(client: ArtifactClient, legacy: ArtifactReceipt, content: string): ArtifactClient {
  return {
    ...client,
    async preview(receipt, options) {
      try { return await client.preview(receipt, options); }
      catch (cause) {
        if (receipt.id !== legacy.id || receipt.version !== legacy.version) throw cause;
        const fallback: ArtifactPreview = receipt.family === 'markdown'
          ? { kind: 'text', text: content, truncated: false, language: '' }
          : { kind: 'object', uri: receipt.uri, source: content };
        reportActiveUIEvent({ level: 'debug', event: 'artifact.legacy_content', surface: 'chat',
          cause: cause instanceof Error ? cause.message || cause.name : 'host_preview_unavailable',
          fields: { id: receipt.id, version: receipt.version, family: receipt.family, size: receipt.size } });
        return fallback;
      }
    },
  };
}
