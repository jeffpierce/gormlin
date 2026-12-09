"""Summarise one page canvas witness run: per step, the page canvas receipts and the
pane colours the sampler saw, on the sampler's monotonic clock.

Usage: nocdp-canvas-report.py <evidence-dir>  (writes canvas-report.txt there and prints it)

Times are seconds from the step's start mark. A `log` row's time is when the sampler
read the line (within ~60 ms of its write); `frame` rows are captures of the window.
pane_a / pane_b are page background points, marker is the page's colour block.
"""
import json
import os
import sys

out = sys.argv[1]
rows = [json.loads(l) for l in open(os.path.join(out, "timeline.jsonl")) if l.strip()]
# The Windows sampler copies the harness marks into the timeline on its own clock; Linux shares CLOCK_MONOTONIC.
marks = [dict(r["m"], t=r["t"]) for r in rows if r["kind"] == "mark"] or \
    [json.loads(l) for l in open(os.path.join(out, "marks.jsonl")) if l.strip()]
steps = []
for m in marks:
    if m["what"] == "step-start":
        steps.append({"label": m["label"], "start": m["t"], "end": None, "sends": []})
    elif m["what"] == "step-end" and steps and steps[-1]["label"] == m["label"]:
        steps[-1]["end"] = m["t"]
    elif m["what"] in ("send", "done") and steps:
        steps[-1]["sends"].append(m)
KEYS = ("pane_a", "pane_b", "marker")
lines = []
p = lines.append
for s in steps:
    end = s["end"] or float("inf")
    p("== %s (%.1f s)" % (s["label"], (s["end"] or s["start"]) - s["start"]))
    events = []
    for m in s["sends"]:
        what = m["what"] + " " + (json.dumps(m.get("args")) if m["what"] == "send" else m.get("action", ""))
        events.append((m["t"], "harness " + what))
    last = None
    for r in rows:
        if not (s["start"] <= r["t"] <= end):
            continue
        if r["kind"] == "frame":
            px = tuple(r["px"].get(k, "-") for k in KEYS)
            if px != last:
                events.append((r["t"], "frame n=%d %s%s" % (r["n"], " ".join("%s=%s" % kv for kv in zip(KEYS, px)),
                                                         " " + r["png"] if "png" in r else "")))
                last = px
        elif r["kind"] == "log":
            x = r["rec"]
            msg = x.get("msg", "")
            if msg.startswith("cef.page_canvas") or msg.startswith("cef.renderer") or msg.startswith("cef.close"):
                extra = " ".join("%s=%s" % (k, x[k]) for k in ("handle", "browser_id", "phase", "page_kind", "outcome",
                                 "cause", "applied_argb", "renderer_cause", "renderer_exception") if x.get(k) not in (None, ""))
                events.append((r["t"], "LOG %s %s %s %s" % (x.get("time", "")[11:23], x.get("level"), msg, extra)))
        elif r["kind"] == "log_rotated":
            events.append((r["t"], "host log rotated"))
    for t, e in sorted(events, key=lambda e: e[0]):
        p("  +%6.3f %s" % (t - s["start"], e))
text = "\n".join(lines) + "\n"
open(os.path.join(out, "canvas-report.txt"), "w").write(text)
sys.stdout.write(text)
