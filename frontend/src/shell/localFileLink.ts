/** A local file a link points at: its full path, and the line the link named. */
export interface LocalFileTarget {
  readonly path: string;
  readonly line?: number;
}

/** How Gormlin opens a local file: rendered in its document view, shown in a Browser tab, or handed to the editor. */
export type LocalFileKind = 'document' | 'browser' | 'editor';

/** The shape of contracts/catalog/local-file-kinds.v1.json. */
export interface LocalFileKinds {
  readonly documents: readonly string[];
  readonly images: Readonly<Record<string, string>>;
  readonly pages: readonly string[];
}

const SCHEME = /^[A-Za-z][A-Za-z0-9+.-]+:/;
const FILE_URL = /^file:\/\/(?:localhost)?(\/.*)$/i;
const DRIVE = /^\/?[A-Za-z]:[\\/]/;

function decoded(text: string): string {
  try { return decodeURIComponent(text); } catch { return text; }
}

function withLine(path: string, digits: string | undefined): LocalFileTarget {
  const line = digits === undefined ? 0 : Number(digits);
  return line > 0 ? { path, line } : { path };
}

/** Splits `#L42`, `#L42C7`, `:42` or `:42:7` off the end of a target into a line; any other `#fragment` is dropped. */
function splitLine(target: string): LocalFileTarget {
  const hash = target.indexOf('#');
  if (hash >= 0) return withLine(target.slice(0, hash), /^L(\d+)(?:C\d+)?$/i.exec(target.slice(hash + 1))?.[1]);
  const suffix = /:(\d+)(?::\d+)?$/.exec(target);
  return suffix === null ? { path: target } : withLine(target.slice(0, suffix.index), suffix[1]);
}

function decodedTarget(split: LocalFileTarget, path: string): LocalFileTarget {
  return split.line === undefined ? { path } : { path, line: split.line };
}

/**
 * Reads a link target as a full local file path, or null when it is not one.
 * Accepts `/C:/dir/f.md`, `C:\dir\f.md`, `C:/dir/f.md`, `file:///C:/dir/f.md`,
 * `file:///home/x/f.md` and `/home/x/f.md`, with percent escapes decoded and a
 * line suffix split off. The path is sent as written; the host decides whether it exists.
 */
export function localFileTarget(href: string | null | undefined): LocalFileTarget | null {
  let target = href?.trim() ?? '';
  const fileURL = FILE_URL.exec(target);
  if (fileURL !== null) target = fileURL[1];
  else if (SCHEME.test(target)) return null;
  const split = splitLine(target);
  const path = decoded(split.path);
  if (path.includes('\0')) return null;
  if (DRIVE.test(path)) return decodedTarget(split, path.startsWith('/') ? path.slice(1) : path);
  return path.startsWith('/') && !path.startsWith('//') ? decodedTarget(split, path) : null;
}

/** A link inside a document: a full path, or a path relative to the document's folder (the host resolves `..`). */
export function documentFileTarget(href: string | null | undefined, folder: string): LocalFileTarget | null {
  const absolute = localFileTarget(href);
  const target = href?.trim() ?? '';
  if (absolute !== null || target === '' || target.startsWith('#') || target.startsWith('//') || SCHEME.test(target)) return absolute;
  const split = splitLine(target.split('?')[0]);
  const relative = decoded(split.path);
  if (relative === '' || relative.includes('\0')) return null;
  const separator = folder.includes('\\') && !folder.includes('/') ? '\\' : '/';
  return decodedTarget(split, `${folder}${separator}${relative}`);
}

/** The last segment of a path, either separator. */
export function fileName(path: string): string {
  return path.split(/[\\/]/).filter((part) => part !== '').pop() ?? path;
}

/** The folder that holds a file, without a trailing separator. */
export function fileFolder(path: string): string {
  return path.slice(0, Math.max(path.lastIndexOf('/'), path.lastIndexOf('\\')));
}

function extension(path: string): string {
  const name = fileName(path);
  const dot = name.lastIndexOf('.');
  return dot > 0 ? name.slice(dot).toLowerCase() : '';
}

/** True when the file is an image the app draws itself. */
export function isLocalImage(path: string, kinds: LocalFileKinds): boolean {
  return Object.prototype.hasOwnProperty.call(kinds.images, extension(path));
}

/** Markdown renders in the app, images and pages open in a Browser tab, everything else in the editor. */
export function localFileKind(path: string, kinds: LocalFileKinds): LocalFileKind {
  const ext = extension(path);
  if (kinds.documents.includes(ext)) return 'document';
  return isLocalImage(path, kinds) || kinds.pages.includes(ext) ? 'browser' : 'editor';
}
