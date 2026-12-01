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
| html (hostile) | `title:"Hostile page", path:"W\hostile.html"` | a frame; an alert about a script error or a blocked navigation; Download still offered; `artifact.render_failed` in the log |
| mermaid | `title:"Flow", path:"W\flow.mmd"` | a rendered flowchart |
| pdf | `title:"Report", path:"W\report.pdf"` | page 1 only |
| spreadsheet | `title:"Budget", path:"W\sheet.xlsx"` | first 10 rows, columns A, B, C ... Z, AA ... AD |
| spreadsheet (csv) | `title:"Table", path:"W\table.csv"` | 4 rows |
| presentation | `title:"Deck", path:"W\deck.pptx"` | slide 1 |
| audio | `title:"Tone", path:"W\tone.wav"` | an audio player (1 s, 440 Hz) |
| video | `title:"Clip", path:"W\clip.mp4"` | a video player (2 s, moving colour, 32x32) |
| markdown | `title:"Notes", path:"W\notes.md"` | the first lines rendered; the artifact also opens in the Board slot or badges the Artifacts tab |
| code | `title:"Widget", path:"W\widget.go"` | highlighted Go |
| code (toml) | `title:"Config", path:"W\config.toml", family:"code", language:"toml"` | highlighted TOML |
| code (bash) | `title:"Build script", path:"W\build.sh", family:"code", language:"bash"` | highlighted shell |
| text | `title:"Plain notes", path:"W\notes.txt", family:"text"` | the text |
| document | `title:"Plan", path:"W\plan.docx"` | a title card (no preview in chat); opens in the Board slot / badges the tab |
| archive | `title:"Bundle", path:"W\bundle.zip"` | a title card |
| file | `title:"Blob", path:"W\blob.bin"` | a title card |

Text families can also be sent as `content` instead of `path` (up to 1 MiB).
