# Artifact witness fixtures

One tiny real file per artifact family. Regenerate with `go run ./tools/artifactfixtures`; `go test ./tools/artifactfixtures`
runs each one through the app's own preview engines.

Make each call from a chat (the agent calls the `artifact` tool). `W` is this directory's full path, for example
`C:\...\gormlin\internal\artifactsvc\testdata\witness`. Every call is `action: "create"` with a `title` and a `path`.

| Family | Call (arguments besides `action: "create"`) | Collapsed chat row should show |
|---|---|---|
| image | `title:"Chart", path:"W\chart.png"` | the picture itself |
| svg | `title:"Teapot", path:"W\teapot-mini.svg"` | the teapot drawing |
| html | `title:"Counter page", path:"W\page.html"` | a sandboxed frame; the Click me button counts |
| html (hostile) | `title:"Hostile page", path:"W\hostile.html"` | a frame; an alert about a script error or a blocked navigation; Download still offered; INFO `artifact.render_failed` (`page_script_exception` or `navigation_blocked`) |
| mermaid | `title:"Flow", path:"W\flow.mmd"` | a rendered flowchart |
| pdf | `title:"Report", path:"W\report.pdf"` | page 1 only |
| spreadsheet | `title:"Budget", path:"W\sheet.xlsx"` | first 10 rows, columns A, B, C ... Z, AA ... AD |
| spreadsheet (csv) | `title:"Table", path:"W\table.csv"` | 4 rows |
| presentation | `title:"Deck", path:"W\deck.pptx"` | slide 1 |
| audio | `title:"Tone", path:"W\tone.wav"` | an audio player (1 s, 440 Hz) |
| video | `title:"Clip", path:"W\clip.mp4"` | a video player (2 s, moving colour, 32x32) |
| markdown | `title:"Notes", path:"W\notes.md"` | the first lines rendered; the artifact also opens in the Board slot or badges the Artifacts tab |
| code | `title:"Widget", path:"W\widget.go"` | highlighted Go |
| code (toml) | `title:"Config", path:"W\config.toml"` (no family or language hint) | highlighted TOML; the header says `config.toml`, not `config.txt` |
| code (bash) | `title:"Build script", path:"W\build.sh"` (no hint) | highlighted shell; the header says `build.sh` |
| text | `title:"Plain notes", path:"W\notes.txt", family:"text"` | the text |
| document | `title:"Plan", path:"W\plan.docx"` | a title card (no preview in chat); opens in the Board slot / badges the tab |
| archive | `title:"Bundle", path:"W\bundle.zip"` | a title card |
| file | `title:"Blob", path:"W\blob.bin"` | a title card |

Text families can also be sent as `content` instead of `path` (up to 1 MiB).

## Also check (round 2)

- **Jeff's old teapot (bug 506).** Scroll to the 2026-11-30 22:10 `artifact` call whose result carries `"kind":"svg"` and no id. The
  collapsed row must show the teapot, with Download, after an app reload too (history cuts that 20 KB result to a plain text
  block; the card is rebuilt from its digest). Log: `artifact.record_missing` (debug) only if the host has no record for it, and
  then the card is drawn from the stored object.
- **Hostile page containment.** The hostile.html frame's `location.href` must be blocked, not navigated: look for
  DEBUG `artifact iframe navigation blocked` (module browser, cause `artifact_frame_navigation`; run with `--debug=browser`) and INFO `artifact.render_failed` cause `navigation_blocked` (not an outage WARN).
- **Viewer extras.** In the Artifacts tab: svg/html/mermaid/markdown have Source + Copy source; image/svg/pdf/mermaid/slides zoom;
  image has Copy image; spreadsheets have Copy table; PDF has Go to page; text and markdown have Copy. The header shows who, when,
  which run and the sha256. Library header: "Open text artifacts automatically" off stops the Board-slot / badge behaviour
  (`artifact.auto_open` cause `auto_open_turned_off`, `artifact.pref_changed` INFO).
- **Blocked navigation is per frame.** Show the hostile page and a second html artifact (page.html) in the Artifacts tab, then click a link in
  hostile.html. Only the hostile frame shows "attempted to navigate away"; page.html shows nothing and logs nothing. Each frame is named
  `gormlin-artifact-preview-<16 hex>` and the shell addresses the event to that name.
- **Truncation is said.** A text artifact over 1 MiB (e.g. `path` to a 3 MiB log) shows "Showing only the start of this ... file" in the viewer and
  Copy reports "Copied only the shown start of the text"; a spreadsheet with more rows than loaded says "Copied only the N loaded rows of M".
- **Open in app** refuses anything outside the allowlist (OOXML/ODF documents, raster pictures, sound, video, plain data, zip). html, htm, svg, xml, rtf, doc, xls and ppt are refused too (the default browser would show markup from file:// with no CSP; legacy Office files carry no mark-of-the-web); use Download or Reveal:
  a `file` artifact named `x.rdp` or `report.pdf.exe` logs INFO `artifact open_external refused` with `code=ERR-ARTIFACT-OPEN-BLOCKED`.
