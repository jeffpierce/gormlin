export type ImageImportAction = 'begin' | 'chunk' | 'commit' | 'status' | 'abort';
export type ImageImportState = 'receiving' | 'processing' | 'ready' | 'failed' | 'aborted';

export interface ImageImportCoordinate {
  readonly page_token: string; readonly conversation_id: string; readonly attachment_id: string;
  readonly attachment_revision: number;
  readonly draft_id: string;
}
export interface ImageImportBegin extends ImageImportCoordinate {
  readonly action: 'begin'; readonly request_id: string; readonly filename: string; readonly size: number;
}
export interface ImageImportUploadAction extends ImageImportCoordinate {
  readonly action: Exclude<ImageImportAction, 'begin'>; readonly upload_id: string;
}
export interface ImageImportChunk extends ImageImportUploadAction {
  readonly action: 'chunk'; readonly offset: number; readonly data: string;
}
export type ImageImportRequest = ImageImportBegin | ImageImportChunk | (ImageImportUploadAction & { readonly action: 'commit' | 'status' | 'abort' });

/** The stored object an import produced: an image block, or a document block for a text file or PDF. */
export interface CanonicalAttachmentBlock {
  readonly type: 'image' | 'document'; readonly uri: string; readonly media_type: string;
  readonly size: number; readonly filename: string;
}
export interface ImageImportReply {
  readonly upload_id: string; readonly state: ImageImportState; readonly offset: number;
  readonly attachment?: CanonicalAttachmentBlock; readonly width?: number; readonly height?: number;
  readonly error_code?: string; readonly error?: string;
}
