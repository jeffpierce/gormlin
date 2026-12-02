package main

// Pages from the uifix3 a3 review (C:\Users\jeffr\projects\.gormlin-build-tmp\artifacts-ui-review3-shots\a3\reviewer-scripts):
// a page that paints only html light, pages that strip the frame's lifts (the attribute once; the lift stylesheet once
// or every time it appears), a page whose getComputedStyle throws, and steady adders/rewriters (a dark paragraph every
// 200 ms, a clock rewritten every 500 ms, a light paragraph every 16 ms). frontend/tests/artifact-shots-timeline.mjs
// counts the artifact.* events each one logs per second and samples its text contrast.

const rvHead = `<!doctype html><html><head><style>body{font-family:sans-serif}</style></head><body><h1 style="color:#1a1a2e">`

var reviewPages = []struct{ name, title, content string }{
	{"html-rv-strip-sheet", "RV strip sheet", rvHead + `Strip sheet</h1><p id="p1" data-shots-probe style="color:#333">p1 #333; lift sheet removed at 2.5 s.</p>` +
		`<p id="p2" data-shots-probe class="c">p2 class #2b2b40</p><style>.c{color:#2b2b40}</style>` +
		`<script>setTimeout(function(){var s=document.querySelector('style[data-gormlin-lift-sheet]');if(s)s.remove();document.documentElement.setAttribute('data-rv','stripped:'+!!s)},2500)</script></body></html>`},
	{"html-rv-strip-attr", "RV strip attr", rvHead + `Strip attr</h1><p id="a1" data-shots-probe style="color:#333">a1 #333; data-gormlin-lift stripped at 2.5 s.</p>` +
		`<p id="a2" data-shots-probe style="color:#1F3864">a2 #1F3864</p>` +
		`<script>setTimeout(function(){var n=document.querySelectorAll('[data-gormlin-lift]');n.forEach(function(e){e.removeAttribute('data-gormlin-lift')});document.documentElement.setAttribute('data-rv','stripped:'+n.length)},2500)</script></body></html>`},
	{"html-rv-strip-sheet-loop", "RV strip sheet loop", rvHead + `Strip sheet loop</h1><p id="q1" data-shots-probe style="color:#333">q1 #333; sheet removed whenever it appears.</p>` +
		`<script>var k=0;function z(){var s=document.querySelector('style[data-gormlin-lift-sheet]');if(s){s.remove();k++;document.documentElement.setAttribute('data-rv','removed:'+k)}}` +
		`new MutationObserver(z).observe(document.documentElement,{childList:true,subtree:true});setInterval(z,50)</script></body></html>`},
	{"html-rv-gcs-throws", "RV gcs throws", rvHead + `GCS throws</h1><p style="color:#333">#333 at load</p><div id="d"></div>` +
		`<script>window.getComputedStyle=function(){throw new Error('hostile getComputedStyle')};var i=0;` +
		`setInterval(function(){var p=document.createElement('p');p.style.color='#333';p.textContent='added '+(i++);document.getElementById('d').appendChild(p)},100)</script></body></html>`},
	{"html-rv-html-white", "RV html white", `<!doctype html><html><head><style>html{background:#fff}body{color:#222;font-family:sans-serif;padding:16px}</style></head>` +
		`<body><h1>Html-only white page</h1><p>html is #fff, body has no background, text #222.</p></body></html>`},
	{"html-rv-forever-dark", "RV forever dark", rvHead + `Forever dark</h1><div id="d"></div><script>var i=0;` +
		`setInterval(function(){var p=document.createElement('p');p.style.color='#333';p.textContent='tick '+(i++);document.getElementById('d').appendChild(p)},200)</script></body></html>`},
	{"html-rv-clock", "RV clock", rvHead + `Clock</h1><div id="c"></div><script>var i=0;` +
		`setInterval(function(){document.getElementById('c').innerHTML='<span style="color:#333">time '+(i++)+'</span>'},500)</script></body></html>`},
	// From the a4 review: a page whose body turns light every other 60 ms (artifact-shots-forge.mjs counts what it logs).
	{"html-rv-toggle", "RV toggle", `<!doctype html><html><head><style>body{color:#222;font-family:sans-serif}.w{background:#fff}</style></head>` +
		`<body><h1>Toggle</h1><p>body light every other 60 ms</p><script>var n=0;setInterval(function(){n++;document.body.classList.toggle('w');document.documentElement.setAttribute('data-rv','toggles:'+n)},60)</script></body></html>`},
	{"html-rv-forever-light", "RV forever light", rvHead + `Forever light</h1><div id="d"></div><script>var i=0;` +
		`setInterval(function(){var p=document.createElement('p');p.textContent='light '+(i++);document.getElementById('d').appendChild(p)},16)</script></body></html>`},
}
