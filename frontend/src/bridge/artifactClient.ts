import {
  SchemaArtifactsList, SchemaArtifactsOpenExternal, SchemaArtifactsPreview, SchemaArtifactsRead, SchemaArtifactsReveal,
} from './generated/artifacts.gen';
import type {
  ArtifactsListQuery, ArtifactsListReply, ArtifactsOpenCommand, ArtifactsOpenReply, ArtifactsPreviewReply,
  ArtifactsPreviewRequest, ArtifactsReadReply,
} from './generated/artifacts.gen';
import type { ClientRequest } from './clientRequests';

// Replies come from Gormlin's own host and are typed by the generated wire layer.
// A refusal or failure is a reply with a typed `failure`, not a bridge error, so
// the page can show the real cause.
export function artifactRequests(request: ClientRequest) {
  return {
    /** Lists latest artifact versions, newest first; omit conversation_id for all conversations. */
    listArtifacts: async (query: ArtifactsListQuery): Promise<ArtifactsListReply> =>
      (await request('query', SchemaArtifactsList, { ...query }, [SchemaArtifactsList], 30_000)) as ArtifactsListReply,
    /** Reads every version's receipt of one artifact, oldest first. */
    readArtifact: async (id: string): Promise<ArtifactsReadReply> =>
      (await request('query', SchemaArtifactsRead, { id }, [SchemaArtifactsRead], 30_000)) as ArtifactsReadReply,
    /** A cache miss in the PDF or Office engines can take seconds; the host bounds it at 25 s. */
    previewArtifact: async (query: ArtifactsPreviewRequest): Promise<ArtifactsPreviewReply> =>
      (await request('query', SchemaArtifactsPreview, { ...query }, [SchemaArtifactsPreview], 60_000)) as ArtifactsPreviewReply,
    /** Operator action: writes the bytes under the app data folder and opens them with the default app. */
    openArtifactExternal: async (command: ArtifactsOpenCommand): Promise<ArtifactsOpenReply> =>
      (await request('command', SchemaArtifactsOpenExternal, { ...command }, [SchemaArtifactsOpenExternal], 60_000)) as ArtifactsOpenReply,
    /** Operator action: shows the written file in Explorer or Finder. */
    revealArtifact: async (command: ArtifactsOpenCommand): Promise<ArtifactsOpenReply> =>
      (await request('command', SchemaArtifactsReveal, { ...command }, [SchemaArtifactsReveal], 60_000)) as ArtifactsOpenReply,
  };
}
