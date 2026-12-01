import type { ArtifactPreview } from './artifactTypes';
import { artifactImageSrc } from '../shell/transcriptToolResultParsing';

export async function copyText(text: string): Promise<void> {
  if (typeof navigator === 'undefined' || !navigator.clipboard) throw new Error('clipboard_unavailable');
  await navigator.clipboard.writeText(text);
}

/** What Copy / Copy source says it copied: the whole text, or only the start the preview holds (the file is longer). */
export function textCopied(truncated: boolean, what = 'text'): string {
  return truncated ? 'Copied only the shown start of the text: the file is longer. Download it for the rest.' : `Copied ${what}.`;
}

/** The loaded rows of a sheet as tab-separated text, which pastes into a spreadsheet as a table. */
export function sheetAsTSV(preview: Extract<ArtifactPreview, { kind: 'spreadsheet' }>): string {
  const clean = (cell: string): string => cell.replace(/[\t\r\n]+/g, ' ');
  return preview.rows.map((row) => row.map(clean).join('\t')).join('\n');
}

/** What Copy table says it copied: all of the sheet, or only the rows loaded so far (the rest load from the viewer). */
export function tableCopied(preview: Extract<ArtifactPreview, { kind: 'spreadsheet' }>): string {
  const total = preview.sheets.find((sheet) => sheet.name === preview.sheet)?.total_rows ?? preview.rows.length;
  if (!preview.truncated && preview.rows.length >= total) return 'Copied table.';
  return `Copied only the ${preview.rows.length.toLocaleString()} loaded rows of ${total.toLocaleString()}. Load more rows, or download the file, for the rest.`;
}

/** A picture on the clipboard as PNG (the only image type browsers accept), converted through a canvas when it is not one. */
export async function copyImage(uri: string): Promise<void> {
  if (typeof navigator === 'undefined' || !navigator.clipboard || typeof ClipboardItem === 'undefined') throw new Error('clipboard_unavailable');
  const response = await fetch(artifactImageSrc(uri));
  if (!response.ok) throw new Error(`http_${response.status}`);
  let blob = await response.blob();
  if (blob.type !== 'image/png') {
    const bitmap = await createImageBitmap(blob);
    const canvas = document.createElement('canvas');
    canvas.width = bitmap.width; canvas.height = bitmap.height;
    const context = canvas.getContext('2d');
    if (!context) throw new Error('canvas_unavailable');
    context.drawImage(bitmap, 0, 0);
    blob = await new Promise<Blob>((resolve, reject) => canvas.toBlob((out) => out ? resolve(out) : reject(new Error('png_encode_failed')), 'image/png'));
  }
  await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })]);
}
