import catalog from '../../../contracts/catalog/local-file-kinds.v1.json';
import { fileName, isLocalImage, localFileKind, type LocalFileKind, type LocalFileKinds } from './localFileLink';

/** contracts/catalog/local-file-kinds.v1.json, the only list of files Gormlin shows itself (the host reads the same file). */
const KINDS: LocalFileKinds = catalog;

export const fileKindOf = (path: string): LocalFileKind => localFileKind(path, KINDS);
export const isImageFile = (path: string): boolean => isLocalImage(path, KINDS);

/** The accessible name and tooltip of a local file link say what a click does. */
export function localFileLabel(path: string): string {
  const name = fileName(path);
  return fileKindOf(path) === 'editor' ? `Open ${name} in your editor` : `Open ${name}`;
}
