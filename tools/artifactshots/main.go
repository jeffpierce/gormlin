// Command artifactshots prepares what the artifact render harness (frontend/tests/fixtures/artifact-shots) draws: every
// witness fixture in internal/artifactsvc/testdata/witness created through the real artifact tool into a scratch store,
// the host's own inline and full previews of each (the same artifactsvc the app runs), and an id-less legacy SVG result
// like the 2026-11-30 teapot, whose host record has no created time.
//
//	go run ./tools/artifactshots -out <dir> [-legacy <teapot-artifact-lines.jsonl>]
//
// <dir>/data.json holds the cards, list and previews; <dir>/lan/objects is the object store, laid out as the LAN view's
// /lan/objects URLs, so a plain HTTP server rooted at the harness serves every preview picture.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/artifactsvc"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

const conversation = "a11ce5a11ce5a11ce5a11ce5a11ce5a1"

// The README's witness calls, in its order.
var fixtures = []struct{ name, title, file, family string }{
	{"image", "Chart", "chart.png", ""}, {"svg", "Teapot", "teapot-mini.svg", ""},
	{"html", "Counter page", "page.html", ""}, {"html-hostile", "Hostile page", "hostile.html", ""},
	{"mermaid", "Flow", "flow.mmd", ""}, {"pdf", "Report", "report.pdf", ""},
	{"spreadsheet", "Budget", "sheet.xlsx", ""}, {"csv", "Table", "table.csv", ""},
	{"presentation", "Deck", "deck.pptx", ""}, {"audio", "Tone", "tone.wav", ""},
	{"video", "Clip", "clip.mp4", ""}, {"markdown", "Notes", "notes.md", ""},
	{"code", "Widget", "widget.go", ""}, {"code-toml", "Config", "config.toml", ""},
	{"code-bash", "Build script", "build.sh", ""}, {"text", "Plain notes", "notes.txt", "text"},
	{"document", "Plan", "plan.docx", ""}, {"archive", "Bundle", "bundle.zip", ""},
	{"file", "Blob", "blob.bin", ""},
}

// Card is one artifact tool result as a chat row holds it: the block's text and whether it is a json block (a fresh
// receipt) or a plain text block (an older result, or one history shortened).
type Card struct {
	Name  string `json:"name"`
	Kind  string `json:"block_kind"`
	Text  string `json:"text"`
	Title string `json:"title"`
}

type data struct {
	Conversation string                                `json:"conversation"`
	Cards        []Card                                `json:"cards"`
	List         seam.ArtifactsListReply               `json:"list"`
	Reads        map[string]seam.ArtifactsReadReply    `json:"reads"`
	Previews     map[string]seam.ArtifactsPreviewReply `json:"previews"`
}

func main() {
	out := flag.String("out", "", "harness data directory (created)")
	legacy := flag.String("legacy", "", "optional transcript lines holding an id-less legacy svg artifact result")
	witness := flag.String("witness", filepath.Join("internal", "artifactsvc", "testdata", "witness"), "witness fixture directory")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "artifactshots: -out is required")
		os.Exit(2)
	}
	if err := run(*out, *witness, *legacy); err != nil {
		fmt.Fprintln(os.Stderr, "artifactshots:", err)
		os.Exit(1)
	}
}

func run(out, witness, legacyPath string) error {
	scratch, err := os.MkdirTemp("", "artifactshots-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	store := &artifact.Store{Root: filepath.Join(scratch, "records"), Objects: objects.Store{Root: filepath.Join(out, "lan", "objects")}}
	svc := artifactsvc.New(store, filepath.Join(scratch, "open"), nil, nil)
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull}, StandingAgentID: "agent:prime:main",
		OperationID: "2b3c39767e5706037a79baf9922093b5", ConversationTarget: seam.ConversationCoordinate{ConversationID: conversation},
		// The harness reads only the repository's own witness fixtures.
		AuthorizeAction: func(context.Context, string, string, map[string]any) error { return nil }})
	handle := artifact.Handler(store)
	d := data{Conversation: conversation, Reads: map[string]seam.ArtifactsReadReply{}, Previews: map[string]seam.ArtifactsPreviewReply{}}
	for _, f := range fixtures {
		path, err := filepath.Abs(filepath.Join(witness, f.file))
		if err != nil {
			return err
		}
		args := map[string]string{"action": "create", "title": f.title, "path": path}
		if f.family != "" {
			args["family"] = f.family
		}
		raw, _ := json.Marshal(args)
		res, err := handle(ctx, tools.ToolCall{Name: "artifact", Arguments: raw})
		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
		d.Cards = append(d.Cards, Card{Name: f.name, Kind: "json", Text: res.Content, Title: f.title})
	}
	// Two pages that name dark text and no background (common in generated pages and in Word documents): they must stay
	// readable on the dark app, on the app's own surface (artifactFrameScript lifts their colors).
	ink, err := darkInkCards(ctx, handle, scratch)
	if err != nil {
		return err
	}
	d.Cards = append(d.Cards, ink...)
	attack, err := attackCards(ctx, handle)
	if err != nil {
		return err
	}
	d.Cards = append(d.Cards, attack...)
	card, err := legacyCard(ctx, store, legacyPath, filepath.Join(witness, "teapot-mini.svg"))
	if err != nil {
		return err
	}
	d.Cards = append(d.Cards, card)
	d.List = svc.List(ctx, seam.ArtifactsListQuery{ConversationID: conversation, Limit: 100})
	if !d.List.OK {
		return fmt.Errorf("list: %+v", d.List.Failure)
	}
	for _, r := range d.List.Receipts {
		d.Reads[r.ID] = svc.Read(ctx, seam.ArtifactsReadQuery{ID: r.ID})
		for _, mode := range []seam.ArtifactPreviewMode{seam.ArtifactPreviewInline, seam.ArtifactPreviewFull} {
			reply := svc.Preview(ctx, seam.ArtifactsPreviewRequest{ID: r.ID, Version: r.Version, Mode: mode})
			if !reply.OK {
				fmt.Fprintf(os.Stderr, "artifactshots: preview %s %s %s: %+v\n", r.Title, r.Family, mode, reply.Failure)
			}
			d.Previews[fmt.Sprintf("%s|%d|%s", r.ID, r.Version, mode)] = reply
		}
	}
	raw, err := json.MarshalIndent(d, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "data.json"), raw, 0o644); err != nil {
		return err
	}
	fmt.Printf("artifactshots: %d cards, %d listed, %d previews -> %s\n", len(d.Cards), len(d.List.Receipts), len(d.Previews), filepath.Join(out, "data.json"))
	return nil
}

// legacyCard is an older artifact result: no id and the document's own content, as the 2026-11-30 teapot was written.
// Its host record is written the way such records were (no family, no created time), so list and read return the
// host's sentinel time for it, as they do for the real teapot.
func legacyCard(ctx context.Context, store *artifact.Store, transcript, fallback string) (Card, error) {
	item, err := legacyResult(transcript)
	if err != nil {
		return Card{}, err
	}
	if item == nil {
		svg, err := os.ReadFile(fallback)
		if err != nil {
			return Card{}, err
		}
		item = map[string]any{"version": 1, "title": "Teapot (legacy result)", "kind": "svg", "content": string(svg),
			"author_agent": "agent:prime:main", "operation_id": "2b3c39767e5706037a79baf9922093b5"}
	}
	content, _ := item["content"].(string)
	ref, err := store.Objects.Put(ctx, []byte(content), "image/svg+xml")
	if err != nil {
		return Card{}, err
	}
	item["digest"], item["size"], item["conversation"] = ref.Digest, ref.Size, conversation
	manifest := map[string]any{"id": "2d5ccf5dcbd9f8c83767a52fb5c12d90", "versions": []map[string]any{{"version": 1, "title": item["title"],
		"kind": "svg", "digest": ref.Digest, "size": ref.Size, "conversation": conversation, "author_agent": item["author_agent"], "operation_id": item["operation_id"]}}}
	if err := os.MkdirAll(store.Root, 0o755); err != nil {
		return Card{}, err
	}
	raw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(store.Root, "2d5ccf5dcbd9f8c83767a52fb5c12d90.json"), raw, 0o644); err != nil {
		return Card{}, err
	}
	text, _ := json.Marshal(item)
	title, _ := item["title"].(string)
	return Card{Name: "legacy-teapot", Kind: "text", Text: string(text), Title: title}, nil
}

// legacyResult finds the first artifact tool result in transcript lines that is an id-less svg document.
func legacyResult(path string) (map[string]any, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for scan.Scan() {
		var found map[string]any
		walk(json.RawMessage(scan.Bytes()), &found)
		if found != nil {
			return found, nil
		}
	}
	return nil, scan.Err()
}

func walk(raw json.RawMessage, found *map[string]any) {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return
	}
	var visit func(any)
	visit = func(v any) {
		if *found != nil {
			return
		}
		switch x := v.(type) {
		case map[string]any:
			if text, ok := x["text"].(string); ok && strings.Contains(text, `"kind":"svg"`) {
				var item map[string]any
				if json.Unmarshal([]byte(text), &item) == nil && item["id"] == nil && item["content"] != nil {
					*found = item
					return
				}
			}
			for _, c := range x {
				visit(c)
			}
		case []any:
			for _, c := range x {
				visit(c)
			}
		}
	}
	visit(v)
}
