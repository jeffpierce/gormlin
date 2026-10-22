import type { GeneratedImageInfo } from './generatedImage';

export type ToolResultBlock =
  | { readonly kind: 'image'; readonly uri: string; readonly mediaType: string; readonly filename: string; readonly size: number | null; readonly generated?: GeneratedImageInfo; readonly rawData?: unknown }
  | { readonly kind: 'json' | 'text'; readonly text: string; readonly rawData?: unknown }
  | { readonly kind: 'audio' | 'document' | 'resource'; readonly uri?: string; readonly mediaType: string; readonly filename: string; readonly size: number | null; readonly text?: string; readonly rawData?: unknown }
  | { readonly kind: 'resource_link'; readonly uri: string; readonly text: string; readonly rawData?: unknown }
  | { readonly kind: 'opaque'; readonly observedType: string; readonly raw?: unknown };

export interface ToolResultArtifactRef { readonly uri: string; readonly media_type: string; readonly size: number; readonly sha256: string }
