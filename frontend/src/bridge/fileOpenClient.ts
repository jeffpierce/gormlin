import { SchemaFileOpen } from './generated/fileOpen.gen';
import type { FileOpenCommand, FileOpenReply } from './generated/fileOpen.gen';
import type { ClientRequest } from './clientRequests';

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function fileOpenRequests(request: ClientRequest) {
  return {
    /** Opens, reads or resolves one local file the person clicked; a refusal is a reply with a sentence, not an error. */
    openFile: async (command: FileOpenCommand): Promise<FileOpenReply> =>
      (await request('command', SchemaFileOpen, { ...command }, [SchemaFileOpen], 30_000)) as FileOpenReply,
  };
}
