import type { ToolResultArtifactRef, ToolResultBlock } from './transcriptToolResultTypes';
import { generatedImageInfo } from './generatedImage';
import { artifactToolResult, type ArtifactToolResult } from './artifactDocument';

function isObject(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null && !Array.isArray(value); }

export function contentText(value: unknown): string {
  if (isObject(value) && isObject(value.content)) return contentText(value.content);
  if (typeof value === 'string') return value;
  if (isObject(value) && Array.isArray(value.blocks)) {
    const texts = value.blocks.filter(isObject).filter((b) => b.type === 'text' || b.type === 'reasoning')
      .map((b) => typeof b.text === 'string' ? b.text : '').filter((t) => t.length > 0);
    if (texts.length > 0) return texts.join('\n');
  }
  if (value === null || value === undefined) return '';
  try { return JSON.stringify(value); } catch { return ''; }
}

const ARTIFACT_SCHEME = 'gormlin-artifacts://';
export function artifactImageSrc(uri: string): string {
  const remote = typeof location !== 'undefined' && (location.protocol === 'http:' || location.protocol === 'https:');
  if (/^gormlin-objects:\/\/sha256\/[a-f0-9]{2}\/[a-f0-9]{2}\/[a-f0-9]{64}$/.test(uri)) {
    const path = uri.slice('gormlin-objects://'.length);
    return remote ? new URL(`/lan/objects/${path}`, location.origin).href : `https://gormlin-objects/${path}`;
  }
  if (uri.startsWith(ARTIFACT_SCHEME)) {
    const path = uri.slice(ARTIFACT_SCHEME.length);
    return remote ? new URL(`/lan/artifacts/${path}`, location.origin).href : `https://gormlin-artifacts/${path}`;
  }
  return uri;
}

/** The artifact a tool call's result blocks describe, if the call was the artifact tool's and one of its blocks is a receipt. */
export function artifactResultOf(toolName: string, blocks: readonly ToolResultBlock[] | undefined): ArtifactToolResult | null {
  if (toolName !== 'artifact' || blocks === undefined) return null;
  for (const block of blocks) {
    // History cuts a long result to a plain text block (its structured data is dropped), so a text block counts too.
    if (block.kind !== 'json' && block.kind !== 'text') continue;
    const found = artifactToolResult(toolName, block.text);
    if (found !== null) return found;
  }
  return null;
}

export function resultBlocks(value: unknown): readonly ToolResultBlock[] {
  if (isObject(value) && isObject(value.content)) value = value.content;
  if (!isObject(value) || !Array.isArray(value.blocks)) return [];
  const blocks: ToolResultBlock[] = [];
  for (const raw of value.blocks) {
    if (!isObject(raw)) continue;
    if (raw.type === 'image' && typeof raw.uri === 'string' && raw.uri !== '') blocks.push({ kind: 'image', uri: raw.uri,
      mediaType: typeof (raw.media_type ?? raw.MediaType) === 'string' ? String(raw.media_type ?? raw.MediaType) : '',
      filename: typeof (raw.filename ?? raw.Filename) === 'string' ? String(raw.filename ?? raw.Filename) : '',
      size: typeof (raw.size ?? raw.Size) === 'number' ? Number(raw.size ?? raw.Size) : null,
      generated: generatedImageInfo(raw.generated ?? raw.Generated), rawData: raw.data });
    else if (raw.type === 'json' && typeof raw.text === 'string') blocks.push({ kind: 'json', text: raw.text });
    else if (raw.type === 'text' && isObject(raw.data) && typeof raw.data.source_type === 'string') blocks.push({ kind: 'text', text: typeof raw.text === 'string' ? raw.text : '', rawData: raw.data });
    else if (raw.type === 'text' && raw.data !== undefined) blocks.push({ kind: 'json', text: typeof raw.data === 'string' ? raw.data : JSON.stringify(raw.data) });
    else if (raw.type === 'text' && typeof raw.text === 'string') blocks.push({ kind: 'text', text: raw.text, rawData: raw.data });
    else if (['audio', 'document', 'resource'].includes(String(raw.type))) blocks.push({ kind: raw.type as 'audio' | 'document' | 'resource', uri: typeof raw.uri === 'string' ? raw.uri : undefined,
      mediaType: typeof raw.media_type === 'string' ? raw.media_type : '', filename: typeof raw.filename === 'string' ? raw.filename : '', size: typeof raw.size === 'number' ? raw.size : null, text: typeof raw.text === 'string' ? raw.text : undefined, rawData: raw.data });
    else if (raw.type === 'tool_reference' && typeof raw.text === 'string') blocks.push({ kind: 'text', text: `Tool loaded: ${raw.text}`, rawData: raw.data });
    else if (raw.type === 'resource_link' && typeof raw.uri === 'string') blocks.push({ kind: 'resource_link', uri: raw.uri, text: typeof raw.text === 'string' ? raw.text : '', rawData: raw.data });
    else if (typeof raw.type === 'string') blocks.push({ kind: 'opaque', observedType: raw.type, raw });
  }
  return blocks;
}

export function resultMetadata(value: unknown): unknown {
  if (!isObject(value)) return undefined;
  const metadata = value.result_metadata ?? value.metadata;
  if (typeof metadata === 'string') { try { return JSON.parse(metadata); } catch { return metadata; } }
  return metadata;
}

export function structuredResultContent(value: unknown): unknown {
  if (!isObject(value)) return undefined;
  // Preserve property presence: explicit JSON null is returned data, while an
  // omitted field must remain undefined for projections that describe it.
  const data = 'structured_content' in value ? value.structured_content : value.structuredContent;
  if (typeof data === 'string') { try { return JSON.parse(data); } catch { return data; } }
  return data;
}

export function originalResultRef(value: unknown): ToolResultArtifactRef | undefined {
  if (!isObject(value)) return undefined;
  const ref = value.original_result;
  if (!isObject(ref) || typeof ref.uri !== 'string' || typeof ref.media_type !== 'string' || typeof ref.size !== 'number' || typeof ref.sha256 !== 'string') return undefined;
  return { uri: ref.uri, media_type: ref.media_type, size: ref.size, sha256: ref.sha256 };
}
