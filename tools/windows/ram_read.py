"""Read one host-3410 RAM pilot evidence directory (B of A/B/C): stdlib only, read-only, returns one dict.

A missing, damaged or failed measurement raises EvidenceError instead of reading green. CSV windows are the
pilot stopwatch (started just before Start-Process); log times are anchored to process_created_at.
"""

from __future__ import annotations

import csv, gzip, json, math, re, statistics
from datetime import datetime, timezone
from pathlib import Path

LANES = {"jobs": 120, "usage": 120, "roster": 20, "refusal": 2, "observation": 6}
TODAY = {"attempts": 9_951, "session_groups": 368, "provider_groups": 3, "agent_groups": 7}
PERIOD = {"attempts": 8_921, "session_groups": 242, "provider_groups": 1, "agent_groups": 4}
SCRIPTED = {"today": 120, "period": 120, "plans": 120, "commands": 60, "unfinished": 60, "both": 2}
INDEX_FILES = {"child": 1_578, "command": 12_752}
USAGE_FIELDS = ("today_attempts", "valued_attempts", "unpriced_attempts", "providers", "sessions", "agents", "plan_attempts", "plan_unpriced", "plan_coverage", "plan_spend", "estimated_attempts", "estimated_spend", "api_equivalent_attempts", "api_equivalent_spend")
USAGE_INTS = {"today_attempts": 9_951, "valued_attempts": 9_951, "unpriced_attempts": 0, "providers": 3, "sessions": 368, "agents": 7, "plan_attempts": 8_921, "plan_unpriced": 0, "estimated_attempts": 7_461, "api_equivalent_attempts": 2_490}
USAGE_MONEY = ("plan_spend", "estimated_spend", "api_equivalent_spend")
HEAP = ("live", "heap", "unused", "free", "released", "total", "allocs", "cycles", "gc_cpu")
LOCAL_ORIGINS = ("http://localhost:11434", "http://127.0.0.1:11434")
MOVE_NOTE = "retained jobs scan: files moved or deleted while it ran"
UNREADABLE = ("job file unreadable", "conversation.child.job_unreadable", "usage: line unreadable", "usage: month file unreadable", "usage: torn replay line skipped", "child capture failures: a child job could not be read; it is passed over")
KEEP = frozenset({"ram.start", "ram.done", "ram.failed", "ram.lane", "ram.usage", "ram.sample", "boot receipt", "boot stage timing",
                  "boot background stage done", "boot background stage failed", "retained jobs scan", MOVE_NOTE, "job file unreadable",
                  "conversation: worker roster read", "conversation: worker roster walk", "conversation: worker roster still loading",
                  "conversation: worker roster answered from a read that finished moments ago", "usage: summary read", "usage.plan_credit.period",
                  "usage: month replayed", "usage: log loaded", "jobs index built", "command jobs list read",
                  "command jobs list read without the full index", "conversation.child.assignments_loaded", "shutdown receipt",
                  "pricing reads served from a fixed local page"})
_ISO = re.compile(r"^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?Z$")

class EvidenceError(ValueError):
    """The evidence directory does not carry what the frozen contract requires."""

def _fail(tag, message):
    raise EvidenceError(f"{tag}: {message}")

def _raw(record, key, tag, prefix=""):
    value = record.get(prefix + key)
    if value is None: _fail(tag, f"{record.get('msg')} lacks {prefix}{key}")
    return value

def _num(record, key, tag, prefix=""):
    value = _raw(record, key, tag, prefix)
    if isinstance(value, bool) or not isinstance(value, (int, float)): _fail(tag, f"{record.get('msg')} has no numeric {prefix}{key}")
    return value

def _int(record, key, tag, prefix=""):
    value = _raw(record, key, tag, prefix)
    text = value.strip() if isinstance(value, str) else value
    if isinstance(text, bool) or not re.fullmatch(r"-?\d+", str(text)): _fail(tag, f"{record.get('msg')} {prefix}{key}={value!r} is not an integer")
    return int(text)

def _float(record, key, tag, prefix=""):
    value = _raw(record, key, tag, prefix)
    if isinstance(value, bool) or not isinstance(value, (str, int, float)): _fail(tag, f"{record.get('msg')} {prefix}{key}={value!r} is not a number")
    try: return float(value)
    except ValueError: _fail(tag, f"{record.get('msg')} {prefix}{key}={value!r} is not a number")

def _stamp(text, tag):
    match = _ISO.match(text.strip()) if isinstance(text, str) else None
    if not match: _fail(tag, f"unparsable log time {text!r}")
    parts = [int(match.group(index)) for index in range(1, 7)]
    return datetime(*parts, int((match.group(7) or "0")[:6].ljust(6, "0")), tzinfo=timezone.utc)  # logs are UTC "Z"; anything else is damage

def _lines(path, compressed, tag):
    opener = gzip.open if compressed else open
    with opener(path, "rt", encoding="utf-8", newline="") as handle:
        for number, line in enumerate(handle, 1):
            line = line.strip()
            if not line: continue
            try: record = json.loads(line)
            except ValueError: _fail(tag, f"{path.name} line {number} is not JSON: {line[:120]!r}")
            if not isinstance(record, dict): _fail(tag, f"{path.name} line {number} is not a JSON object")
            yield record

def _kept(logs, tag):
    active = logs / "gormlin.log.jsonl"
    if not active.is_file(): _fail(tag, "the active gormlin.log.jsonl was not copied")
    segments = sorted(logs.glob("gormlin.log.jsonl.segment-*.gz"), key=lambda path: int(path.name.split("segment-")[1].split("-")[0]))
    if not segments: _fail(tag, "no gormlin.log.jsonl.segment-*.gz; the log never rotated")
    kept = []
    for path in [*segments, active]:
        for record in _lines(path, path != active, tag):
            msg = record.get("msg")
            if msg in KEEP or record.get("level") in ("WARN", "ERROR") or (msg == "unit.end" and record.get("unit_kind") == "provider.read.attempt"):
                kept.append(record)
    return kept, len(segments)

def _samples(path, tag):
    if not path.is_file(): _fail(tag, "samples.csv is missing")
    wanted = ("elapsed_ms", "ws", "private", "peak_ws", "peak_private", "cpu_seconds")
    rows = []
    with path.open("r", encoding="utf-8", newline="") as handle:
        reader = csv.DictReader(handle)
        if reader.fieldnames is None or any(name not in reader.fieldnames for name in wanted): _fail(tag, f"samples.csv header {reader.fieldnames!r} lacks a sample column")
        for row in reader:
            try: rows.append({"elapsed_ms": int(row["elapsed_ms"]), "ws": int(row["ws"]), "private": int(row["private"]), "peak_ws": int(row["peak_ws"]), "peak_private": int(row["peak_private"]), "cpu_seconds": float(row["cpu_seconds"])})
            except (TypeError, ValueError): _fail(tag, f"samples.csv line {reader.line_num} is not numeric")
    if len(rows) < 1_500: _fail(tag, f"samples.csv holds {len(rows)} samples, under the 1500 the run needs")
    for before, row in zip(rows, rows[1:]):
        gap = row["elapsed_ms"] - before["elapsed_ms"]
        if gap <= 0: _fail(tag, f"sample elapsed_ms goes {before['elapsed_ms']} -> {row['elapsed_ms']}")
        if gap > 2_000: _fail(tag, f"sample gap {gap} ms at {row['elapsed_ms']} ms, over 2 s")
        row["cpu_seconds"] >= before["cpu_seconds"] or _fail(tag, f"sample cpu_seconds falls at {row['elapsed_ms']} ms")
    if rows[0]["elapsed_ms"] > 2_000: _fail(tag, f"first sample at {rows[0]['elapsed_ms']} ms; startup was not sampled")
    if rows[-1]["elapsed_ms"] < 380_000: _fail(tag, f"last sample at {rows[-1]['elapsed_ms']} ms; the run never settled")
    return rows

def _select(records, msg, **fields):
    return [record for record in records if record.get("msg") == msg and all(record.get(key) == value for key, value in fields.items())]

def _one(records, tag, msg, **fields):
    found = _select(records, msg, **fields)
    if len(found) != 1: _fail(tag, f"expected exactly one {msg} {fields}, saw {len(found)}")
    return found[0]

def _walks(records, tag):
    """Pair roster read lines with their walk. A walk's own line is written while its final page is built, BEFORE that
    page's read line (worker_roster.go:247 vs :20); walk_id alone recurs (a reused first page), so each fresh
    (computed/walk_expired) read opens a new occurrence and the line closes it once its page count is reached."""
    occs, live, closing, orphans = [], {}, {}, 0
    for record in records:
        msg, wid = record.get("msg"), str(record.get("walk_id") or "")
        if msg == "conversation: worker roster walk": closing[wid] = record; continue
        if msg != "conversation: worker roster read" or record.get("outcome") != "served": continue
        fresh = record.get("inventory_source") in ("computed", "walk_expired")
        if fresh: live[wid] = {"reads": [], "walk": None}; occs.append(live[wid])
        elif wid not in live: orphans += 1; continue
        occ, line = live[wid], closing.get(wid)
        occ["reads"].append(record)
        if line is not None and len(occ["reads"]) == _int(line, "pages", tag): occ["walk"] = line; del closing[wid], live[wid]
        elif line is not None and fresh: del closing[wid]  # the line of an earlier occurrence of this id, never completed
    out = {"walk_orphan_pages": orphans, "walk_row_mismatch": 0}
    for name in ("full", "partial", "incomplete"): out.update({f"{name}_{key}": 0 for key in ("walks", "walk_ms_max", "next_pages", "next_ms_sum", "next_ms_max", "next_row_opens", "next_decoded")})
    for occ in occs:
        walk = occ["walk"]
        name = "incomplete" if walk is None else "full" if (_int(walk, "pages", tag), _int(walk, "rows", tag)) == (32, 1_578) else "partial"
        out[f"{name}_walks"] += 1
        if walk is not None:
            out[f"{name}_walk_ms_max"] = max(out[f"{name}_walk_ms_max"], _int(walk, "walk_ms", tag))
            out["walk_row_mismatch"] += sum(_int(page, "rows", tag) for page in occ["reads"]) != _int(walk, "rows", tag)
        for page in occ["reads"][1:]:  # the fresh page is in roster; these are the later pages that used its walk
            elapsed = _int(page, "elapsed_ms", tag)
            out[f"{name}_next_pages"] += 1; out[f"{name}_next_ms_sum"] += elapsed; out[f"{name}_next_ms_max"] = max(out[f"{name}_next_ms_max"], elapsed)
            out[f"{name}_next_row_opens"] += _int(page, "row_job_files_opened", tag); out[f"{name}_next_decoded"] += _int(page, "child_bodies_decoded", tag)
    out["walk_unreconciled"] = out["incomplete_walks"] + orphans + out["walk_row_mismatch"]
    return out

def read(root: Path, tag: str) -> dict:
    base = Path(root) / tag
    if not base.is_dir(): _fail(tag, f"no evidence directory {base}")
    rows = _samples(base / "samples.csv", tag)
    records, segments = _kept(base / "logs", tag)

    def bad(message): _fail(tag, message)
    def span(low, high, name):
        part = [row for row in rows if low <= row["elapsed_ms"] <= high]
        if not part: bad(f"no sample in the {name} window {low // 1000}-{high // 1000} s")
        return part
    first, work, settled = span(0, 60_000, "first"), span(120_000, 220_000, "working"), span(340_000, 380_000, "settled")
    peak_ws, peak_private = max(row["peak_ws"] for row in rows), max(row["peak_private"] for row in rows)
    max_gap = max(second["elapsed_ms"] - before["elapsed_ms"] for before, second in zip(rows, rows[1:]))
    first_peak_ms = next(row["elapsed_ms"] for row in rows if row["peak_ws"] == peak_ws)
    first_peak_private_ms = next(row["elapsed_ms"] for row in rows if row["peak_private"] == peak_private)
    anchor = _one(records, tag, "boot stage timing", stage="process-start")
    if not isinstance(anchor.get("process_created_at"), str): bad("the process-start boot stamp carries no process_created_at")
    created = _stamp(anchor["process_created_at"], tag)
    def at(record): return int(round((_stamp(record.get("time"), tag) - created).total_seconds() * 1000))
    if (failed := _select(records, "ram.failed")): bad(f"ram.failed was reported: {failed[0].get('cause') or failed[0].get('ui.stage')!r}")
    start, done = _one(records, tag, "ram.start"), _one(records, tag, "ram.done")
    start_ms, done_ms = at(start), at(done)
    if not 0 < start_ms < 340_000: bad(f"ram.start at {start_ms} ms is outside the measured window")
    if done_ms >= 340_000: bad(f"ram.done at {done_ms} ms; the workload did not finish before 340 s")
    if (_int(start, "lanes", tag, "ui."), _int(done, "lanes", tag, "ui."), _int(done, "lanes_ok", tag, "ui.")) != (5, 5, 5): bad("five passing lanes not reported")
    lane_records, lanes = _select(records, "ram.lane"), {}
    for record in lane_records: lanes[str(_raw(record, "name", tag, "ui."))] = record
    if len(lane_records) != len(LANES) or set(lanes) != set(LANES): bad(f"ram.lane names {sorted(lanes)} are not the five lanes")
    for name, count in LANES.items(): _int(lanes[name], "count", tag, "ui.") == count or bad(f"ram.lane {name} counted {lanes[name].get('ui.count')}, not {count}")
    p95 = {name: _int(record, "p95_ms", tag, "ui.") for name, record in lanes.items()}
    go = _select(records, "ram.sample")
    if not 1_200 <= len(go) <= 1_700: bad(f"{len(go)} ram.sample receipts, outside the 1200-1700 run bound")
    previous = None
    for record in go:
        current = [_num(record, key, tag) for key in ("allocs", "cycles", "gc_cpu")]
        if previous is not None: current[0] >= previous[0] and current[1] >= previous[1] and current[2] + 1e-6 >= previous[2] or bad(f"ram.sample counters fall at {record.get('time')}")
        previous = current
    go_ms = [at(record) for record in go]
    gaps = [second - first for first, second in zip(go_ms, go_ms[1:])]
    if min(gaps) < 0 or max(gaps) > 2_000: bad(f"ram.sample receipts are out of order or have a gap over 2 s (gaps {min(gaps)}..{max(gaps)} ms)")
    def heap_at(target, limit=1_000):
        index = min(range(len(go)), key=lambda i: abs(go_ms[i] - target))
        if abs(go_ms[index] - target) > limit: bad(f"no ram.sample within {limit} ms of {target} ms; nearest is {abs(go_ms[index] - target)} ms away")
        return dict({key: _num(go[index], key, tag) for key in HEAP}, elapsed_ms=go_ms[index], distance_ms=abs(go_ms[index] - target))

    heap = {key: heap_at(target) for key, target in (("60", 60_000), ("180", 180_000), ("360", 360_000), ("last", go_ms[-1]))}
    heap["peak"] = heap_at(first_peak_ms, 10 ** 9)  # the sampler may start after an early peak: distance_ms says so
    builds, indexes = _select(records, "jobs index built"), {}
    for kind, files in INDEX_FILES.items():
        found = [record for record in builds if record.get("kind") == kind]
        if not found: bad(f"no jobs index built receipt for kind {kind}")
        if any(_int(record, "files", tag) != files or _int(record, "unreadable", tag) or _num(record, "bytes", tag) <= 0 for record in found): bad(f"{kind} index does not read {files} files with none unreadable")
        packed = found[-1].get("packed")
        indexes[kind] = {"files": files, "bytes": int(_num(found[-1], "bytes", tag)), "unreadable": 0, "builds": len(found), "elapsed_ms": _int(found[-1], "elapsed_ms", tag), "packed": int(packed) if isinstance(packed, (int, float)) else None}
    if tag.startswith("c") and not indexes["child"]["packed"]: bad("the candidate child index packed no body")
    for msg in UNREADABLE: _select(records, msg) == [] or bad(f"{msg} was logged")
    if _select(records, MOVE_NOTE): bad("a retained scan saw job files move or vanish while it ran")
    loaded = _one(records, tag, "usage: log loaded")
    if _int(loaded, "requests", tag) != 178_905: bad(f"usage: log loaded requests={loaded.get('requests')}, not 178905")
    replay_ms = _int(loaded, "replay_ms", tag)
    replayed = _select(records, "usage: month replayed")
    if not replayed or sum(_int(record, "skipped", tag) for record in replayed): bad("usage replay is missing or skipped lines")
    if sum(_int(record, "lines", tag) for record in replayed) != 178_905: bad("usage replay lines do not add up to requests")
    loads = _select(records, "conversation.child.assignments_loaded")
    if not loads: bad("no conversation.child.assignments_loaded receipt")
    for load in loads:
        if _int(load, "children", tag) != 1_578 or _int(load, "results_rebuilt", tag) != 1_578: bad(f"child load rebuilt {load.get('children')}/{load.get('results_rebuilt')}, not 1578")
        if tag.startswith("c") and _num(load, "results_projected", tag) <= 0: bad("the candidate child load projected no result")
    child_load_ms = _int(loads[-1], "elapsed_ms", tag)
    projected = loads[-1].get("results_projected"); projected = int(projected) if isinstance(projected, (int, float)) else None
    usage = {key[3:]: value for key, value in _one(records, tag, "ram.usage").items() if isinstance(key, str) and key.startswith("ui.")}
    if set(usage) != set(USAGE_FIELDS) or any(not isinstance(value, str) for value in usage.values()): bad(f"ram.usage carries {sorted(usage)}, not the frozen 14 string fields")
    for key, want in USAGE_INTS.items(): re.fullmatch(r"\d+", usage[key]) and int(usage[key]) == want or bad(f"ram.usage {key}={usage[key]!r}, expected {want}")
    if usage["plan_coverage"] != "complete" or any(not 0 < _float(usage, key, tag) < math.inf for key in USAGE_MONEY): bad("ram.usage is not a complete, positively priced reading")

    def matches(record, want): return all(_int(record, key, tag) == value for key, value in want.items())
    summaries = _select(records, "usage: summary read")
    today = [record for record in summaries if matches(record, TODAY)]
    period = [record for record in summaries if matches(record, PERIOD)]
    if len(today) < 120 or len(period) < 120: bad(f"usage summary reads: {len(today)} today, {len(period)} period; expected 120 each")
    plans = _select(records, "usage.plan_credit.period")
    if len(plans) < 120: bad(f"only {len(plans)} plan credit periods; --debug=pricing did not take effect")
    for plan in plans: _int(plan, "attempt_count", tag) == 8_921 and _float(plan, "estimated_spend", tag) > 0 or bad(f"plan credit {plan.get('attempt_count')} attempts / {plan.get('estimated_spend')} spend is not the seeded plan")
    by_state = {}
    for record in _select(records, "command jobs list read"):
        state = record.get("state")
        if not isinstance(state, str): bad("command jobs list read has no state")
        entry = by_state.setdefault(state, {"reads": 0, "rows": 0, "decoded": 0, "elapsed_ms": 0, "sources": {}})
        entry["reads"] += 1; entry["rows"] += _int(record, "rows", tag); entry["decoded"] += _int(record, "decoded", tag)
        entry["elapsed_ms"] = max(entry["elapsed_ms"], _int(record, "elapsed_ms", tag))
        source = record.get("source") if isinstance(record.get("source"), str) else ""
        entry["sources"][source] = entry["sources"].get(source, 0) + 1
    if by_state.get("", {}).get("reads", 0) < 60 or by_state.get("unfinished", {}).get("reads", 0) < 60: bad(f"command jobs list reads by state: { {key: value['reads'] for key, value in by_state.items()} }")
    fast_reads = len(_select(records, "command jobs list read without the full index"))
    served = [record for record in _select(records, "conversation: worker roster read") if record.get("outcome") == "served"]
    roster = []
    for record in served:
        source = record.get("inventory_source")
        if source not in ("computed", "walk_expired"): continue
        if _int(record, "job_files_known", tag) <= 0: bad("a fresh roster inventory listed no job files")
        roster.append({"walk_id": str(record.get("walk_id") or ""), "inventory_source": source, "job_files_known": _int(record, "job_files_known", tag), "job_files_read": _int(record, "job_files_read", tag), "child_bodies_decoded": _int(record, "child_bodies_decoded", tag), "child_bodies_kept": _int(record, "child_bodies_kept", tag), "row_job_files_opened": _int(record, "row_job_files_opened", tag), "rows": _int(record, "rows", tag), "elapsed_ms": _int(record, "elapsed_ms", tag), "end_ms": at(record)})
    if not roster: bad("no roster page read a fresh inventory")
    roster.sort(key=lambda entry: entry["end_ms"])
    walks = _select(records, "conversation: worker roster walk")
    walk_counts = _walks(records, tag)
    scans = []
    for record in _select(records, "retained jobs scan"):
        if record.get("kind") != "child": continue
        archive = record.get("archive")
        if not isinstance(archive, bool): bad("a child retained scan has no archive bool")
        listed, elapsed = _int(record, "listed", tag), _int(record, "elapsed_ms", tag)
        if listed != (5_095 if archive else 1_578): bad(f"child scan archive={archive} listed {listed}, not {5_095 if archive else 1_578}")
        checked, end = record.get("checked"), at(record)
        scans.append({"caller": str(record.get("caller") or ""), "archive": archive, "checked": checked if isinstance(checked, bool) else None, "listed": listed, "read": _int(record, "read", tag), "kept": _int(record, "kept", tag), "not_kept": _int(record, "not_kept", tag), "elapsed_ms": elapsed, "start_ms": end - elapsed, "end_ms": end})
    scans.sort(key=lambda entry: entry["start_ms"])
    hot = [scan for scan in scans if not scan["archive"] and scan["caller"].endswith(".workerRosterOrigins")]
    both = [scan for scan in scans if scan["archive"] and scan["caller"].endswith(".retainedRefusals")]
    if len(hot) < 2 or len(both) < 2: bad(f"child scans: {len(hot)} hot, {len(both)} both-home; expected two of each")
    if any(scan["archive"] and scan["checked"] for scan in scans) or (tag.startswith("c") and any(scan["checked"] is not True for scan in hot)):
        bad("checked=true is required on candidate warm scans and absent from archive scans")
    diag = _select(records, "shutdown receipt", stage="shutdown-diag")
    if len(diag) != 1: bad(f"expected one shutdown-diag receipt, saw {len(diag)}")
    dropped = _int(diag[0], "dropped", tag)
    if dropped: bad(f"the file sink dropped {dropped} lines")
    exits = _select(records, "shutdown receipt", stage="exit")
    if not exits or any(_int(record, "code", tag) != 0 for record in exits): bad("no clean shutdown receipt")
    if _select(records, "shutdown failed"): bad("the diagnostic file sink failed to close")
    _one(records, tag, "boot receipt", stage="homes-open")
    if not [record for record in _select(records, "boot receipt", stage="run-complete") if record.get("reason") == "exit-after-seconds"]: bad("no run-complete exit-after-seconds receipt")
    for stage in ("jobs-index-background", "child-origins-background"):
        finished = _select(records, "boot background stage done", stage=stage)
        if not finished or any(record.get("ok") is not True for record in finished): bad(f"boot background stage {stage} did not finish")
    if _select(records, "boot background stage failed"): bad("a boot background stage failed")
    pricing = _select(records, "pricing reads served from a fixed local page")
    if not pricing or any(record.get("decision") != "offline_source_only" or _int(record, "rate_count", tag) <= 0 for record in pricing): bad("pricing is not served from the fixed offline page with positive rates")
    providers = [record for record in records if record.get("msg") == "unit.end" and record.get("unit_kind") == "provider.read.attempt"]
    for record in providers:
        fields = record.get("fields")
        origin = fields.get("origin") if isinstance(fields, dict) else None
        if origin not in LOCAL_ORIGINS or record.get("effect_state") != "none": bad(f"a provider read went to {origin!r} with effect_state {record.get('effect_state')!r}, not a loopback Ollama origin with no effect")
    warnings = [{"level": str(record.get("level")), "msg": str(record.get("msg")), "cause": str(record.get("cause") or ""), "effect": str(record.get("effect") or "")} for record in records if record.get("level") in ("WARN", "ERROR")][:24]
    counts = {"today": len(today), "period": len(period), "plans": len(plans), "commands": by_state.get("", {}).get("reads", 0), "unfinished": by_state.get("unfinished", {}).get("reads", 0), "roster_pages": len(served), **walk_counts, "hot": len(hot), "both": len(both), "hot_other": len([scan for scan in scans if not scan["archive"]]) - len(hot), "both_other": len([scan for scan in scans if scan["archive"]]) - len(both), "usage_other": len(summaries) - len(today) - len(period), "roster_replayed": len(_select(records, "conversation: worker roster answered from a read that finished moments ago")), "roster_loading": len(_select(records, "conversation: worker roster still loading")), "roster_walk_pages": sum(_int(walk, "pages", tag) for walk in walks), "roster_walk_rows": sum(_int(walk, "rows", tag) for walk in walks), "row_job_files_opened": sum(entry["row_job_files_opened"] for entry in roster), "child_bodies_decoded": sum(entry["child_bodies_decoded"] for entry in roster), "child_bodies_kept": sum(entry["child_bodies_kept"] for entry in roster), "walk_pages_all": sum(1 for record in served if record.get("inventory_source") == "walk"), "roster_page_ms_max": max(entry["elapsed_ms"] for entry in roster), "projected": projected, "projected_measured": projected is not None, "command_fast_diagnostic": fast_reads, "provider_reads": len(providers), "scan_moves": len(_select(records, MOVE_NOTE)), "warnings": sum(1 for record in records if record.get("level") == "WARN"), "errors": sum(1 for record in records if record.get("level") == "ERROR")}
    counts["extras"] = {key: counts[key] - value for key, value in SCRIPTED.items()}
    return {"tag": tag, "segments": segments, "samples": len(rows), "max_gap_ms": max_gap, "peak_ws": int(peak_ws), "peak_private": int(peak_private), "first_ws": max(row["ws"] for row in first), "first_private": max(row["private"] for row in first), "peak_ws_first_minute": max(row["peak_ws"] for row in first), "peak_private_first_minute": max(row["peak_private"] for row in first), "first_peak_ms": first_peak_ms, "first_peak_private_ms": first_peak_private_ms, "work_ws": statistics.median([row["ws"] for row in work]), "work_private": statistics.median([row["private"] for row in work]), "settled_ws": statistics.median([row["ws"] for row in settled]), "settled_private": statistics.median([row["private"] for row in settled]), "cpu_s": max(row["cpu_seconds"] for row in rows), "allocs": _int(go[-1], "allocs", tag), "gc_cpu_s": _num(go[-1], "gc_cpu", tag), "cycles": _int(go[-1], "cycles", tag), "start_ms": start_ms, "done_ms": done_ms, "replay_ms": replay_ms, "child_load_ms": child_load_ms, "command_index_ms": indexes["command"]["elapsed_ms"], "child_index_ms": indexes["child"]["elapsed_ms"], "jobs_p95_ms": p95["jobs"], "usage_p95_ms": p95["usage"], "roster_p95_ms": p95["roster"], "refusal_p95_ms": p95["refusal"], "observation_p95_ms": p95["observation"], "usage": usage, "heap": heap, "indexes": indexes, "command_reads": by_state, "shutdown": {"dropped": dropped, "stderr_dropped": _int(diag[0], "stderr_dropped", tag)}, "pricing": {"decision": pricing[-1].get("decision"), "rate_count": _int(pricing[-1], "rate_count", tag), "snapshot_id": str(pricing[-1].get("snapshot_id") or "")}, "counts": counts, "scans": scans, "roster": roster, "warnings": warnings}
