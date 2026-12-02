package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// Pages that attack the frame's contrast pass (uifix3 review of a2): many dark elements at once, a page that restyles
// a lifted element with its own pairing, a page that rewrites its colors every frame or from its own MutationObserver,
// and a page that paints its own white body (shown as a framed page, Jeff's ruling of 2026-12-01). Elements marked
// data-shots-probe are sampled once per animation frame for 120 frames (measureProbes).

// A 600 x 6 table of #333 cells, there at load.
const tableHTML = `<!doctype html><html><head><style>body{font-family:sans-serif}td{color:#333;padding:0 6px}</style></head>` +
	`<body><h1 style="color:#1a1a2e">600 x 6 dark table</h1><table id="t"></table><script>var t=document.getElementById('t'),h='';` +
	`for(var r=0;r<600;r++){h+='<tr>';for(var c=0;c<6;c++)h+='<td>r'+r+' c'+c+'</td>';h+='</tr>'}t.innerHTML=h</script></body></html>`

// 10,000 #333 paragraphs added at 1.5 s.
const lateManyHTML = `<!doctype html><html><head><style>body{font-family:sans-serif}p{margin:0}</style></head>` +
	`<body><h1 style="color:#1a1a2e">10,000 late paragraphs</h1><div id="slot"></div><script>setTimeout(function(){var f=document.createDocumentFragment();` +
	`for(var i=0;i<10000;i++){var p=document.createElement('p');p.style.color='#333';p.textContent='Late #333 paragraph '+i;f.appendChild(p)}` +
	`document.getElementById('slot').appendChild(f)},1500)</script></body></html>`

// Items lifted at load that the page restyles later: .active (its own light pairing) and .err (red ink) at 1.2 s by a
// timer, and .active on a click.
const staleHTML = `<!doctype html><html><head><style>body{font-family:sans-serif}.item{color:#333;padding:6px}` +
	`.active{background:#fff3cd;color:#664d03}.err{color:#b02a37}</style></head><body><h1 style="color:#1a1a2e">Stale lift page</h1>` +
	`<p id="s1" class="item" data-shots-probe>Item 1 gets .active (#664d03 on #fff3cd) at 1.2 s.</p>` +
	`<p id="s2" class="item" data-shots-probe>Item 2 gets .err (#b02a37 red) at 1.2 s.</p>` +
	`<p id="s3" class="item" data-shots-probe>Item 3 gets .active on a click.</p><button data-shots-click id="b">Activate item 3</button>` +
	`<script>setTimeout(function(){document.getElementById('s1').classList.add('active');document.getElementById('s2').classList.add('err')},1200);` +
	`document.getElementById('b').addEventListener('click',function(){document.getElementById('s3').classList.add('active')})</script></body></html>`

// Text whose color the page rewrites every animation frame (setAttribute and style.color), and text whose color the
// page's own MutationObserver puts back whenever an attribute changes.
const rewriteHTML = `<!doctype html><html><head><style>body{font-family:sans-serif}</style></head><body><h1 style="color:#1a1a2e">Rewrite page</h1>` +
	`<p id="r1" data-shots-probe style="color:#333">r1: style attribute rewritten every frame (setAttribute).</p>` +
	`<p id="r2" data-shots-probe style="color:#333">r2: style.color set every frame.</p>` +
	`<p id="r3" data-shots-probe style="color:#333">r3: the page's own MutationObserver resets the color.</p>` +
	`<script>var r1=document.getElementById('r1'),r2=document.getElementById('r2'),r3=document.getElementById('r3');` +
	`(function tick(){r1.setAttribute('style','color:#333');r2.style.color='#333';requestAnimationFrame(tick)})();` +
	`new MutationObserver(function(){r3.style.color='#333'}).observe(r3,{attributes:true})</script></body></html>`

// A page that paints its own white body with dark text (shown inside a visible page frame, its colors kept).
const whiteHTML = `<!doctype html><html><head><style>body{background:#fff;color:#222;font-family:sans-serif;padding:16px}</style></head>` +
	`<body><h1>White body page</h1><p>This page paints its own white body with #222 text.</p><p>Second paragraph of ordinary text.</p></body></html>`

func attackCards(ctx context.Context, handle tools.RichHandler) ([]Card, error) {
	calls := []struct{ name, title, content string }{
		{"html-attack-table", "Dark table page", tableHTML},
		{"html-attack-late10k", "Late 10k page", lateManyHTML},
		{"html-attack-stale", "Stale lift page", staleHTML},
		{"html-attack-rewrite", "Rewrite page", rewriteHTML},
		{"html-white-body", "White body page", whiteHTML},
	}
	calls = append(calls, reviewPages...)
	var out []Card
	for _, c := range calls {
		raw, _ := json.Marshal(map[string]any{"action": "create", "title": c.title, "content": c.content, "family": "html"})
		res, err := handle(ctx, tools.ToolCall{Name: "artifact", Arguments: raw})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.name, err)
		}
		out = append(out, Card{Name: c.name, Kind: "json", Text: res.Content, Title: c.title})
	}
	return out, nil
}
