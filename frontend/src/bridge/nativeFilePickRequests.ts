/**
 * Page side of gormlin.native.file-pick.v1
 * (contracts/catalog/native-file-pick.v1.md). Opens the native OS GUI file
 * picker; the reply is parsed with the same rigor as an ordinary discovery
 * reply, but its shape is flat (`path`/`provenance`/`cause_type` directly on
 * the reply, never a nested discovery row) because this command reports one
 * resolved path, not a candidate table.
 */
import { FILE_PICK_PURPOSES, NATIVE_FILE_PICK, type FilePickReply, type FilePickRequest, type FilePickStatus } from './nativeFilePickWire';
import { asRefusalCause } from './refusalCause';

type ObjectValue = Record<string, unknown>;
type Request = (kind: string, schema: string, payload: ObjectValue, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

const STATUSES: readonly FilePickStatus[] = ['selected', 'cancelled', 'failed'];

const invalid = (): never => { throw new Error('The host returned an incomplete file-pick observation. Try again.'); };
const object = (value: unknown): ObjectValue => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as ObjectValue : invalid();
const text = (value: unknown, max = 2048): string => typeof value === 'string' && value.length > 0 && value.length <= max ? value : invalid();

function parse(value: unknown): FilePickReply {
  const reply = object(value);
  if (reply.schema_version !== NATIVE_FILE_PICK) return invalid();
  const status = reply.status as FilePickStatus;
  if (!STATUSES.includes(status)) return invalid();
  const purposeRaw = reply.purpose;
  if (!FILE_PICK_PURPOSES.includes(purposeRaw as (typeof FILE_PICK_PURPOSES)[number])) return invalid();
  const purpose = purposeRaw as (typeof FILE_PICK_PURPOSES)[number];
  const path = reply.path === undefined ? undefined : text(reply.path);
  const installationPath = reply.installation_path === undefined ? undefined : text(reply.installation_path);
  const provenance = reply.provenance === undefined ? undefined : (reply.provenance === 'user-picked' ? 'user-picked' as const : invalid());
  if ((status === 'selected') !== (path !== undefined && installationPath !== undefined && provenance !== undefined)) return invalid();
  const cause = asRefusalCause(reply.cause_type);
  if (reply.cause_type !== undefined && cause === undefined) return invalid();
  if (status === 'failed' && cause === undefined) return invalid();
  if (status !== 'failed' && cause !== undefined) return invalid();
  return { schema_version: NATIVE_FILE_PICK, command_id: text(reply.command_id, 128), purpose, status,
    ...(path === undefined ? {} : { path }), ...(installationPath === undefined ? {} : { installation_path: installationPath }),
    ...(provenance === undefined ? {} : { provenance }),
    ...(cause === undefined ? {} : { cause_type: cause }), observed_at: text(reply.observed_at) };
}

export function nativeFilePickRequests(request: Request) {
  return {
    /**
     * Open the native OS file picker for one closed purpose. Never sends a
     * path in - only ever receives one the host itself resolved. A modal OS
     * dialog can sit open a long time, so this waits far longer than an
     * ordinary read before giving up.
     */
    async pickNativeFile(input: FilePickRequest): Promise<FilePickReply> {
      const reply = parse(await request('command', NATIVE_FILE_PICK, { ...input }, [NATIVE_FILE_PICK], 180_000));
      if (reply.command_id !== input.command_id) return invalid();
      return reply;
    },
  };
}
