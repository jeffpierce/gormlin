// One line per shot from the harness's measurements.json (artifact-shots.mjs), written to summary.txt beside it:
//   node tests/artifact-shots-summary.mjs <shots dir>
import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const dir = process.argv[2];
const all = JSON.parse(readFileSync(join(dir, 'measurements.json'), 'utf8'));
const lines = [];
let lowestShell = Infinity; let lowestFrame = Infinity;
for (const [shot, m] of Object.entries(all).sort(([a], [b]) => a.localeCompare(b))) {
  const parts = [`white_px=${m.pixels.white_pixels} longest_white_run=${m.pixels.longest_white_run}`];
  const shell = m.shell_text; if (shell.min_ratio !== null) lowestShell = Math.min(lowestShell, shell.min_ratio);
  parts.push(`shell_text min=${shell.min_ratio} below4.5=${shell.below_4_5}`);
  for (const f of m.frames) {
    if (f.error) { parts.push(`frame ${f.name.slice(-6)} error=${f.error}`); continue; }
    if (f.min_ratio !== null) lowestFrame = Math.min(lowestFrame, f.min_ratio);
    parts.push(`frame ${f.name.slice(-6)} url=${f.url} body_bg=${f.body_bg} text=${f.text_nodes} min=${f.min_ratio} below4.5=${f.below_4_5}${f.borders ? ` borders=${f.borders} border_min=${f.border_min_ratio} borders_below4.5=${f.borders_below_4_5}` : ''}`);
    for (const p of f.probes ?? []) parts.push(`probe ${p.id} below4.5_frames=${p.frames_below_4_5}/${p.frames} min=${p.min_ratio} color=${p.last.color} bg=${p.last.bg} lift=${p.last.lift}`);
    if (f.probes_error) parts.push(`probes error=${f.probes_error}`);
  }
  for (const s of m.shell.sheets) parts.push(`sheet cols=${s.columns} scroll=${s.scrollWidth}/${s.clientWidth} sideways=${s.scrolls_sideways} wrapped=${s.wrapped_cells}/${s.cells} max_lines=${s.max_lines_in_a_cell} AA_lines=${s.aa_header_lines} head=${s.header_position} rownum=${s.row_number_position} ws=${s.cell_white_space}${s.scrolled_by ? ` scrolled_by=${s.scrolled_by} header_top_offset=${s.header_top_offset} rownum_left_offset=${s.row_number_left_offset}` : ''}`);
  for (const g of m.shell.gutters) parts.push(`gutter numbers=${g.numbers} code_lines=${g.code_lines} marker=${g.list_marker} drift=${g.max_drift_px}px`);
  if (m.shell.markdown_code_blocks.length) parts.push(`code_blocks=${m.shell.markdown_code_blocks.length} empty=${m.shell.empty_code_blocks}`);
  if (m.shell.keep) parts.push(`cards=${m.shell.keep.artifact_cards} iframes=${m.shell.keep.iframes} archive=${m.shell.keep.archive_entries === null ? '-' : `${m.shell.keep.archive_entries} (${m.shell.keep.archive_summary})`} 1969=${m.shell.keep.says_1969} controls_px=${m.shell.keep.control_font_px} download=${m.shell.keep.download ? `${m.shell.keep.download.tag}/${m.shell.keep.download.border}` : '-'}`);
  for (const f of m.shell.frames) parts.push(`iframe ${f.name.replace('gormlin-artifact-preview-', 'preview-')} sandbox="${f.sandbox}" ${f.width}x${f.height}${f.page_frame ? ` page_frame border=${f.border} margin=${f.margin} shadow=${f.shadow}` : ''}`);
  if (m.shell.events?.length) parts.push(`events=${JSON.stringify(m.shell.events.map((e) => [e.kind, e.level, e.cause, e.phase, e.added, e.changed, e.checked, e.pending, e.light, e.message].filter((x) => x !== undefined)))}`);
  if (m.clicked?.length) parts.push(`clicked=${m.clicked.map((c) => c.how).join(',')}`);
  if (m.cost) parts.push(`idle_cost script=${m.cost.script_ms}ms task=${m.cost.task_ms}ms per ${m.cost.window_ms}ms`);
  if (m.zoom) for (const [step, z] of Object.entries(m.zoom)) parts.push(`zoom ${step} label=${z.label} page=${z.page_width}/${z.viewer_content_width} scale=${z.scale_of_viewer} sideways=${z.sideways_scroll} left=${z.page_left_px}`);
  if (m.shell.notes.length) parts.push(`notes=${JSON.stringify(m.shell.notes)}`);
  if (m.blocked.length || m.allowed.length) parts.push(`nav blocked=${m.blocked.length} allowed=${m.allowed.length} (${m.navigation})`);
  lines.push(`${shot}: ${parts.join(' | ')}`);
}
const csps = new Set(Object.values(all).flatMap((m) => m.frames.map((f) => f.csp).filter((c) => c !== undefined)));
lines.push(`frame CSPs seen: ${csps.size} distinct: ${[...csps].join(' || ')}`);
lines.push(`lowest shell text ratio ${lowestShell}; lowest artifact frame text ratio ${lowestFrame}`);
writeFileSync(join(dir, 'summary.txt'), `${lines.join('\n')}\n`);
console.log(`${lines.length - 1} shots -> ${join(dir, 'summary.txt')}`);
