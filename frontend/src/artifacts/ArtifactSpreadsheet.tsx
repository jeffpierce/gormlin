import { useState } from 'react';
import type { ArtifactPreview } from './artifactTypes';

/** A, B, ... Z, AA, AB, ... for a zero-based column. */
export function columnLetters(index: number): string {
  let name = '';
  for (let n = index; n >= 0; n = Math.floor(n / 26) - 1) name = String.fromCharCode(65 + (n % 26)) + name;
  return name;
}

type SheetPreview = Extract<ArtifactPreview, { kind: 'spreadsheet' }>;

/**
 * One window of one sheet. Columns are lettered, rows numbered; scrolling to the end asks for the next window. Each cell
 * stays on one line at its natural width (a long one stops at 40ch with an ellipsis and its title holds all of it), and
 * the table scrolls sideways under its sticky header row and row numbers.
 */
export function ArtifactSpreadsheet({ preview, compact, onPreview }: { preview: SheetPreview; compact: boolean; onPreview?: (options: { sheet?: string; row_offset?: number }) => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  async function more() {
    if (!onPreview || busy || !preview.truncated) return;
    setBusy(true);
    try { await onPreview({ sheet: preview.sheet, row_offset: preview.row_offset + preview.rows.length }); } finally { setBusy(false); }
  }
  return <div className="gormlinArtifact__sheetWrap">
    {!compact && preview.sheets.length > 0 && <div className="gormlinArtifact__sheetTabs" role="tablist" aria-label="Spreadsheet sheets">{preview.sheets.map((sheet) =>
      <button type="button" role="tab" aria-selected={sheet.name === preview.sheet} key={sheet.name} onClick={() => { void onPreview?.({ sheet: sheet.name, row_offset: 0 }); }}>{sheet.name}</button>)}</div>}
    <div className="gormlinArtifact__sheetScroll" tabIndex={0} onScroll={(event) => { const node = event.currentTarget; if (!compact && node.scrollTop + node.clientHeight >= node.scrollHeight - 80) void more(); }}>
      <table><thead><tr><th aria-label="Row number" />{Array.from({ length: preview.col_count }, (_, col) => <th key={col}>{preview.columns[col] ?? columnLetters(col)}</th>)}</tr></thead>
        <tbody>{preview.rows.slice(0, compact ? 10 : undefined).map((row, index) =>
          <tr key={preview.row_offset + index}><th>{preview.row_offset + index + 1}</th>{row.map((cell, col) => <td key={col} title={cell.length > 40 || cell.includes('\n') ? cell : undefined}><span className="gormlinArtifact__cell">{cell}</span></td>)}</tr>)}</tbody></table>
    </div>{busy && <span role="status">Loading more rows…</span>}
    {compact && preview.truncated && <p className="gormlinArtifact__note">Showing the first rows. Open the artifact for the rest.</p>}
  </div>;
}
