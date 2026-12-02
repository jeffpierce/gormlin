import type { TranscriptImageSegment } from './Transcript';
import type { ShellMessage } from './transcriptModel';

/** Provenance of an image a model produced (internal/seam/generated_media.go).
 * A failure carries no stored object: the row names why instead. */
export interface GeneratedImageInfo {
  readonly tool: string;
  readonly model: string;
  readonly generator?: string;
  readonly accountId?: string;
  readonly revisedPrompt?: string;
  readonly size?: string;
  readonly quality?: string;
  readonly width?: number;
  readonly height?: number;
  readonly failure?: { readonly code: string; readonly message: string };
}

type ObjectValue = Record<string, unknown>;
const objectValue = (value: unknown): ObjectValue | null =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? value as ObjectValue : null;
const text = (value: unknown, limit = 4000): string | undefined =>
  typeof value === 'string' && value !== '' ? value.slice(0, limit) : undefined;
const count = (value: unknown): number | undefined =>
  typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : undefined;

export function generatedImageInfo(value: unknown): GeneratedImageInfo | undefined {
  const row = objectValue(value);
  if (row === null) return undefined;
  const failure = objectValue(row.failure ?? row.Failure);
  return {
    tool: text(row.tool ?? row.Tool, 64) ?? 'not_reported', model: text(row.model ?? row.Model, 128) ?? '',
    generator: text(row.generator ?? row.Generator, 128), accountId: text(row.account_id ?? row.AccountID, 256),
    revisedPrompt: text(row.revised_prompt ?? row.RevisedPrompt), size: text(row.size ?? row.Size, 32),
    quality: text(row.quality ?? row.Quality, 32), width: count(row.width ?? row.Width), height: count(row.height ?? row.Height),
    failure: failure === null ? undefined : { code: text(failure.code ?? failure.Code, 64) ?? 'not_reported', message: text(failure.message ?? failure.Message, 400) ?? 'The image was not generated.' },
  };
}

let generatedCounter = 0;

/** One canonical image block with generated provenance as a transcript segment;
 * null when the block is not model-produced media. */
export function generatedImageSegment(block: ObjectValue): TranscriptImageSegment | null {
  const generated = generatedImageInfo(block.generated ?? block.Generated);
  if (generated === undefined) return null;
  const uri = typeof (block.uri ?? block.URI) === 'string' ? String(block.uri ?? block.URI) : '';
  const mediaType = typeof (block.media_type ?? block.MediaType) === 'string' ? String(block.media_type ?? block.MediaType) : '';
  const filename = typeof (block.filename ?? block.Filename) === 'string' ? String(block.filename ?? block.Filename) : '';
  const size = block.size ?? block.Size;
  if (uri === '' && generated.failure === undefined) return null;
  generatedCounter += 1;
  return { kind: 'image', id: `generated-image-${generatedCounter}`, generated,
    block: { kind: 'image', uri, mediaType, filename, size: typeof size === 'number' ? size : null } };
}

/** Appends the generated images a flat page content.delta carried (bridge
 * sink_media.go) to the live assistant row, in stream order. Each stream
 * event is projected once, so each image appears once. */
export function withGeneratedImages(message: ShellMessage, delta: { readonly images?: unknown }): ShellMessage {
  if (!Array.isArray(delta.images)) return message;
  let next = message;
  for (const raw of delta.images) {
    const block = objectValue(raw);
    const segment = block === null ? null : generatedImageSegment(block);
    if (segment !== null) next = { ...next, segments: [...next.segments, segment] };
  }
  return next;
}

/** Alt text: the prompt the provider says it drew, or a neutral label. */
export function generatedImageAlt(info: GeneratedImageInfo): string {
  const prompt = info.revisedPrompt?.trim();
  if (!prompt) return 'Generated image';
  return prompt.length > 300 ? `${prompt.slice(0, 299)}…` : prompt;
}

/** Mirrors seam.GeneratorCodexNativeUnreported: Codex's built-in image tool does not report its image model. */
const CODEX_NATIVE_GENERATOR = 'codex_native_image_tool:model_not_reported';
const generatorLabel = (generator: string | undefined): string | undefined =>
  generator === CODEX_NATIVE_GENERATOR ? "Codex's built-in image tool (image model not reported)" : generator;

/** "Made by gpt-image-2 on OpenAI · API key · 1024×1024 · medium". The account
 * is named by its label (generatedImageAccount.tsx); its id is never shown. */
export function generatedImageCaption(info: GeneratedImageInfo, accountLabel?: string): string {
  const parts = [`Made by ${generatorLabel(info.generator) || info.model || 'the model'}${accountLabel ? ` on ${accountLabel}` : ''}`];
  if (info.width && info.height) parts.push(`${info.width}×${info.height}`);
  if (info.quality && info.quality !== 'auto') parts.push(info.quality);
  return parts.join(' · ');
}
