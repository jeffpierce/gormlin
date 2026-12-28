#!/usr/bin/env python3
"""Pair the six seeded RAM launches b1,c1,c2,b2,b3,c3 from evidence alone."""
import json, math, os, statistics, sys
from pathlib import Path
from ram_read import read, USAGE_INTS

LABELS = ("b1","c1","c2","b2","b3","c3"); BASELINE = ("b1","b2","b3"); CANDIDATE = ("c1","c2","c3")
PAIRS = tuple(zip(BASELINE, CANDIDATE)); GIB = 1 << 30; TOL = 2  # b1->c1, b2->c2, b3->c3; TOL: whole-ms rounding for page containment and near-boundary logging ONLY
NUMERIC = ("peak_ws","peak_private","first_ws","first_private","work_ws","work_private",
           "settled_ws","settled_private","cpu_s","allocs","gc_cpu_s","cycles","start_ms",
           "done_ms","replay_ms","child_load_ms","command_index_ms","child_index_ms",
           "jobs_p95_ms","usage_p95_ms","roster_p95_ms","refusal_p95_ms","observation_p95_ms")
LANES = ("jobs_p95_ms","usage_p95_ms","roster_p95_ms","refusal_p95_ms","observation_p95_ms")
LATENCY = ("cpu_s","gc_cpu_s","start_ms","done_ms","replay_ms","child_load_ms","command_index_ms","child_index_ms") + LANES
COUNTS = ("today","period","plans","commands","unfinished","roster_pages","full_walks","hot","both")
WALKS = tuple(f"{n}_{k}" for n in ("full","partial","incomplete") for k in ("walks","walk_ms_max","next_pages","next_ms_sum","next_ms_max","next_row_opens","next_decoded"))
DETAIL = WALKS + ("walk_pages_all","walk_orphan_pages","walk_row_mismatch","walk_unreconciled","roster_replayed","roster_loading","row_job_files_opened",
          "child_bodies_decoded","roster_page_ms_max","hot_other","both_other","usage_other","command_fast_diagnostic","projected","warnings","errors")
# Scripted fixed counts from the hosted shell; stock extras beyond them are reported, never
# normalized away, and never counted as missing. Hot inventories are host-driven and vary, so they are not fixed.
FIXED = {"today":120,"period":120,"plans":120,"commands":60,"unfinished":60,"both":2}
USAGE = ("today_attempts","valued_attempts","unpriced_attempts","providers","sessions","agents",
         "plan_attempts","plan_unpriced","plan_coverage","plan_spend","estimated_attempts",
         "estimated_spend","api_equivalent_attempts","api_equivalent_spend")
MONEY = ("plan_spend","estimated_spend","api_equivalent_spend"); HEAP = ("60","180","360","last","peak")
METRICS = ("live","heap","unused","free","released","total","allocs","cycles","gc_cpu")
SCAN_NUM = ("start_ms","end_ms","listed","read","kept","not_kept")
PAGE = ("end_ms","elapsed_ms","job_files_known","job_files_read","child_bodies_decoded",
        "row_job_files_opened","inventory_source")

def finite(v):
    return isinstance(v,(int,float)) and not isinstance(v,bool) and v == v and abs(v) != float("inf")

def pct(b, v): return None if not b else (v-b)/b*100.0

def save(root, summary):
    (root/"summary.json").write_text(json.dumps(summary, indent=2, sort_keys=True, default=str)+"\n", encoding="utf-8")

def numeric_keys(runs):
    keys = {k for r in runs.values() if isinstance(r,dict) for k,v in r.items() if finite(v)}
    return [k for k in sorted(keys) if all(isinstance(r,dict) and finite(r.get(k)) for r in runs.values())]

def fail(failures, tag, gate, detail):
    failures.append({"tag":tag,"gate":gate,"detail":detail})

def kind(caller, archive):
    if archive is False and caller.endswith(".workerRosterOrigins"): return "hot"
    if archive is True and caller.endswith(".retainedRefusals"): return "both"
    return "full" if archive else "other"

def categories(run):
    scans = run["scans"]
    return {"hot":[s for s in scans if kind(s["caller"],s["archive"]) == "hot"],
            "full":[s for s in scans if s["archive"] is True],
            "both":[s for s in scans if kind(s["caller"],s["archive"]) == "both"],
            "roster":run["roster"]}

def check_run(tag, run, failures):
    if not isinstance(run,dict):
        fail(failures,tag,"run","read() returned no run dict"); return None
    missing = [k for k in NUMERIC if not finite(run.get(k))]
    missing += [k for k in ("usage","heap","counts","scans","roster")
                if not isinstance(run.get(k), dict if k in ("usage","heap","counts") else list)]
    if missing:
        fail(failures,tag,"run","missing or non-numeric: "+", ".join(sorted(set(missing)))); return None
    ok = True
    for k in HEAP:
        s = run["heap"].get(k)
        if not isinstance(s,dict) or not all(finite(s.get(n)) for n in ("elapsed_ms","distance_ms")+METRICS):
            fail(failures,tag,"heap",f"heap sample {k!r} lacks elapsed_ms or a Go metric"); ok = False
    for k in COUNTS:
        if not finite(run["counts"].get(k)):
            fail(failures,tag,"counts",f"counts.{k} missing (commands is state='' only)"); ok = False
        elif k in FIXED and run["counts"][k] < FIXED[k]:
            fail(failures,tag,"counts",f"counts.{k}={run['counts'][k]} below the scripted fixed {FIXED[k]}"); ok = False
    for i, s in enumerate(run["scans"]):
        if (not isinstance(s,dict) or any(not finite(s.get(f)) for f in SCAN_NUM)
                or not isinstance(s.get("archive"),bool) or not isinstance(s.get("caller"),str)):
            fail(failures,tag,"scans",f"scan {i} lacks a numeric/typed field; see summary"); ok = False
    for i, p in enumerate(run["roster"]):
        if (not isinstance(p,dict) or any(not finite(p.get(f)) for f in PAGE[:-1])
                or p.get("inventory_source") not in ("computed","walk_expired")
                or not finite(p.get("job_files_known")) or p["job_files_known"] <= 0):
            fail(failures,tag,"roster",f"roster page {i} lacks a numeric fresh-inventory field; see summary"); ok = False
    return categories(run) if ok else None

def check_scans(tag, cat, failures):
    hot, full, both = cat["hot"], cat["full"], cat["both"]
    if len(hot) < 3: fail(failures,tag,"hot inventories",f"{len(hot)} .workerRosterOrigins scans; need a first plus >=2 warm")
    for i, s in enumerate(hot):
        if s["listed"] != 1578: fail(failures,tag,"hot inventory",f"hot inventory {i} listed {s['listed']}, expected 1578; missing rows are not normal")
    listed = len([s for s in full if s["listed"] == 5095])
    if listed < 2: fail(failures,tag,"full scans",f"{listed} archive child scans listed 5095, expected >=2")
    if len(both) < FIXED["both"]: fail(failures,tag,"refusal scans",f"{len(both)} .retainedRefusals scans, expected >= {FIXED['both']}")

def overlaps(scans):
    # Contended = a strictly positive-duration overlap, no tolerance; disjoint scans are never exempted. Disjoint pairs
    # within TOL ms are only logged (near_boundary): whole-ms log rounding could hide a real overlap or a real gap.
    out, near = [], []
    for i in range(len(scans)):
        for j in range(i+1, len(scans)):
            a, b = scans[i], scans[j]
            lo, hi = max(a["start_ms"],b["start_ms"]), min(a["end_ms"],b["end_ms"])
            kinds = "+".join(sorted((kind(a["caller"],a["archive"]), kind(b["caller"],b["archive"]))))
            if hi > lo: out.append({"a":i,"b":j,"start_ms":lo,"end_ms":hi,"kinds":kinds})
            elif lo-hi <= TOL: near.append({"a":i,"b":j,"gap_ms":lo-hi,"kinds":kinds})
    return out, near

def contains(page, scan):
    return (page["job_files_known"] == scan["listed"] and page["job_files_read"] == scan["read"]
            and page["end_ms"]-page["elapsed_ms"]-TOL <= scan["start_ms"] and scan["end_ms"] <= page["end_ms"]+TOL)

def check_warm(tag, run, cat, failures, investigations):
    cand, roster, scans = tag in CANDIDATE, cat["roster"], run["scans"]
    order = {id(s):i for i,s in enumerate(scans)}
    pairs, near = overlaps(scans); touched = {p["a"] for p in pairs} | {p["b"] for p in pairs}
    # Each hot scan is matched to the fresh roster page containing it by time and listed/read counts, never by
    # ordinal. A scan with no page, or a page claimed by two scans, is ambiguous: flagged, not guessed.
    claims = {order[id(s)]:[j for j,p in enumerate(roster) if contains(p,s)] for s in cat["hot"]}
    owners = {}
    for i, js in claims.items():
        for j in js: owners.setdefault(j, []).append(i)
    warm, clean, rows = cat["hot"][1:], 0, []
    for scan in warm:
        i = order[id(scan)]; js = claims[i]; contended = i in touched
        page = roster[js[0]] if len(js) == 1 and len(owners[js[0]]) == 1 else None
        row = {"scan":i,"contended":contended,"read":scan["read"],"checked":scan["checked"],"page_end_ms":None,"decoded":None,"opened":None}
        rows.append(row)
        if cand and not contended and scan["read"] != 0: fail(failures,tag,"warm reads",f"uncontended warm scan {i} read {scan['read']} job files, expected 0")
        if page is None:
            why = f"claimed by {len(owners[js[0]])} scans" if len(js) == 1 else f"{len(js)} pages contain it"
            investigations.append({"tag":tag,"scan":i,"detail":f"warm scan {i} ({scan['start_ms']}-{scan['end_ms']} ms, listed {scan['listed']}, read {scan['read']}) not reconciled to one roster page: {why}"})
            continue
        row.update(page_end_ms=page["end_ms"], decoded=page["child_bodies_decoded"], opened=page["row_job_files_opened"])
        for name, got in (("child_bodies_decoded",row["decoded"]),("row_job_files_opened",row["opened"])):  # contended pages are reported, never gated
            if cand and not contended and got != 0: fail(failures,tag,"warm page",f"uncontended warm page ending {page['end_ms']} ms {name}={got}, expected 0")
        if not contended and scan["read"] == 0 and row["decoded"] == 0 and row["opened"] == 0: clean += 1
    rereads = len([r for r in rows if not r["contended"] and r["read"] > 0])
    if not cand and rereads < 2: fail(failures,tag,"baseline rereads",f"{rereads} uncontended warm inventories reread job files, expected >=2 (baseline has no warm reuse)")
    if cand:
        if len(warm) < 2: fail(failures,tag,"warm inventories",f"{len(warm)} warm hot inventories, expected >=2")
        if clean < 2: fail(failures,tag,"warm reuse",f"{clean} uncontended warm inventories with zero reads, decodes and row opens, expected >=2")
        for s in warm:
            if s["checked"] is not True: fail(failures,tag,"warm checked",f"warm scan {order[id(s)]} checked={s['checked']!r}, expected true")
    kinds = {}
    for p in pairs: kinds[p["kinds"]] = kinds.get(p["kinds"],0)+1
    return {"overlaps":pairs,"near_boundary":near,"rereading_warm":rereads,"overlap_kinds":kinds,"both_home_overlaps":[p for p in pairs if "both" in p["kinds"].split("+")],"clean_warm":clean,"warm":rows}

def check_usage(tag, fields, failures):
    missing = [k for k in USAGE if k not in fields]
    if missing: fail(failures,tag,"usage","ram.usage lacks "+", ".join(missing))
    if fields.get("plan_coverage") != "complete": fail(failures,tag,"usage",f"plan_coverage={fields.get('plan_coverage')!r}, expected 'complete'")
    counts = {}
    for k, want in USAGE_INTS.items():
        v = fields.get(k)
        if k in missing: continue
        # ram.usage values are log strings: each count is converted here, once, and the strings stay as logged.
        if not (isinstance(v,str) and v.isascii() and v.isdecimal()): fail(failures,tag,"usage",f"ram.usage {k}={v!r} is not a decimal count string"); continue
        counts[k] = int(v)
        if counts[k] != want: fail(failures,tag,"usage",f"ram.usage {k}={counts[k]}, expected {want}")
    for k in MONEY:
        v = fields.get(k)
        try: ok = isinstance(v,str) and 0 < float(v) < math.inf
        except ValueError: ok = False
        if not ok: fail(failures,tag,"usage",f"ram.usage {k}={v!r} is not a finite positive money string")
    return counts

def compare(runs, keys, failures, investigations):
    medians = {}
    for k in keys:
        base = statistics.median([runs[t][k] for t in BASELINE]); cand = statistics.median([runs[t][k] for t in CANDIDATE])
        medians[k] = {"baseline":base,"candidate":cand,"delta":cand-base,"percent":pct(base,cand)}
    gates = []
    for k, minimum in (("peak_ws",GIB),("peak_private",None),("work_ws",0.20),("work_private",0.20),
                       ("settled_ws",0.20),("settled_private",0.20),("allocs",0.50)):
        base, cand = medians[k]["baseline"], medians[k]["candidate"]
        if k in ("peak_ws","peak_private"):
            ok = (base-cand >= minimum) if minimum else (cand < base)
            detail = f"median {k} {base:,.0f} B -> {cand:,.0f} B, fall {base-cand:,.0f} B"
            detail += f"; requires >= {minimum:,} B" if minimum else "; requires any fall"
        else:
            change = None if pct(base,cand) is None else -pct(base,cand)/100; ok = change is not None and change >= minimum
            detail = f"median {k} {base:,.0f} -> {cand:,.0f}, "+("no baseline" if change is None else f"{change*100:.1f}% down")+f"; requires >= {minimum*100:.0f}% down"
        gates.append({"name":k,"ok":bool(ok),"detail":detail})
        if not ok: failures.append({"gate":k,"detail":detail})
    for k in LATENCY:
        base, cand = medians[k]["baseline"], medians[k]["candidate"]
        if base == 0:
            if cand > 0: investigations.append({"key":k,"detail":f"zero-resolution baseline median 0, candidate {cand:g}; no percentage exists"})
        elif cand > base*1.15:
            investigations.append({"key":k,"detail":f"median {k} rose {(cand-base)/base*100:.1f}% ({base:g} -> {cand:g}); >15% regression needs human review"})
    return medians, gates

def pair_deltas(runs, keys):
    return [{"from":before,"to":after,"keys":{
        k:{"delta":runs[after][k]-runs[before][k],"percent":pct(runs[before][k],runs[after][k])} for k in keys}}
        for before, after in PAIRS]

def cell(key, v, signed=False):
    return format(v, ("+" if signed else "")+(",.3f" if key.endswith("_s") else ",.0f"))

def report(runs, medians, pairs, cats, notes, usages, extras):
    print("per-launch values (memory bytes; allocs bytes; cycles count; *_ms milliseconds; *_s seconds):")
    print("field".ljust(20)+"".join(t.rjust(15) for t in LABELS)+"b median".rjust(18)+"c median".rjust(18)+"delta".rjust(15)+"%".rjust(10))
    for key, item in medians.items():
        cells = "".join(f"{cell(key, runs[t][key]):>15}" for t in LABELS)
        shown = "-" if item["percent"] is None else f"{item['percent']:+.1f}%"
        print(f"{key:20}{cells}{cell(key, item['baseline']):>18}{cell(key, item['candidate']):>18}{cell(key, item['delta'], True):>15}{shown:>10}")
    print("per-pair deltas (b1->c1, b2->c2, b3->c3; no averaging across launches):")
    for row in pairs:
        print(f" {row['from']}->{row['to']}: "+" ".join(f"{k} {cell(k, v['delta'], True)}"+("" if v["percent"] is None else f" ({v['percent']:+.1f}%)") for k,v in row["keys"].items()))
    print("heap samples (Go runtime, nearest sample to 60/180/360 s, the last sample and the kernel WS peak; bytes, never summed):")
    for t in LABELS:
        for key in HEAP:
            s = runs[t]["heap"][key]
            print(f" {t} heap {key} "+" ".join(f"{n}={s.get(n)}" for n in METRICS+("elapsed_ms","distance_ms")))
    print("counts (commands is state='' only; stock shell extras kept and reported, never normalized):")
    for t in LABELS:
        counts = runs[t]["counts"]
        print(f" {t}: "+" ".join(f"{k}={counts.get(k)}" for k in COUNTS)+(f" extras={json.dumps(extras[t], sort_keys=True)}" if extras[t] else ""))
        print("   "+" ".join(f"{k}={counts.get(k)}" for k in DETAIL))
    print("child scans (hot = .workerRosterOrigins archive=false; both-home = .retainedRefusals):")
    for t in LABELS:
        cat = cats.get(t)
        if cat is None:
            print(f" {t}: scans unusable; see failed gates"); continue
        groups = {}
        for s in runs[t]["scans"]:
            label = f"{s['caller']}|archive={s['archive']}"; groups[label] = groups.get(label,0)+1
        note = notes[t]
        print(f" {t}: hot={len(cat['hot'])} warm={max(0,len(cat['hot'])-1)} full5095={len([s for s in cat['full'] if s['listed']==5095])} refusals={len(cat['both'])} clean_warm={note['clean_warm']} rereading_warm={note['rereading_warm']} near_boundary={len(note['near_boundary'])} overlaps={len(note['overlaps'])} by kind {json.dumps(note['overlap_kinds'], sort_keys=True)} both_home_overlaps={len(note['both_home_overlaps'])}")
        print("   warm hot scans (*=overlapped another scan; r reads, d decodes, o row opens of the matched fresh page): "+" ".join(f"#{w['scan']}{'*' if w['contended'] else ''}:r{w['read']}/d{w['decoded']}/o{w['opened']}" for w in note["warm"]))
        print("   "+", ".join(f"{label} x{count}" for label,count in sorted(groups.items())))
    print("UI usage (counts and spend; money strings must match across launches):")
    for t in LABELS:
        print(f" {t}: "+" ".join(f"{k}={usages[t].get(k)}" for k in USAGE))

def show_problems(failures, investigations):
    print("failed gates and data errors:")
    for item in failures: print(f" [{item.get('tag','pair')}] {item['gate']}: {item['detail']}")
    if not failures: print(" none")
    print("needs human investigation:")
    for item in investigations: print(f" [{item.get('tag',item.get('key','pair'))}] {item['detail']}")
    if not investigations: print(" none")

def main(argv):
    if len(argv) != 2: print("usage: ram-pair.py <evidence-root>", file=sys.stderr); return 2
    root = Path(argv[1])
    if not root.is_dir(): print(f"evidence root not found: {root}", file=sys.stderr); return 2
    runs, errors = {}, []
    for tag in LABELS:
        try: runs[tag] = read(root, tag)
        except Exception as exc:  # reported with its cause, never hidden
            errors.append({"tag":tag,"error":f"{type(exc).__name__}: {exc}"})
    outcome = os.environ.get("RAM_LAUNCH_OUTCOME", "")  # the workflow's launch step outcome; only the exact string 'success' is a clean run
    if outcome != "success": errors.append({"tag":"launcher","error":f"launch step outcome is {outcome!r}, not 'success'; a failed or cut-short launch yields no medians"})
    summary = {"root":str(root),"labels":list(LABELS),"launch_outcome":outcome,"runs":runs,"errors":errors,
               "failed_gates":[],"investigations":[],"anomalies":{},"medians":{},"gates":[],"pairs":[]}
    if errors:
        save(root, summary)
        print("evidence incomplete; no medians are reported:", file=sys.stderr)
        for item in errors: print(f" read failed: {item['tag']}: {item['error']}", file=sys.stderr)
        print(f"summary: {root/'summary.json'}"); return 2
    failures, investigations, notes, cats, usages, ucounts, extras = [], [], {}, {}, {}, {}, {}
    keys = numeric_keys(runs)
    for tag in LABELS:
        cats[tag] = check_run(tag, runs[tag], failures)
        usages[tag] = runs[tag].get("usage") if isinstance(runs[tag].get("usage"), dict) else {}
        ucounts[tag] = check_usage(tag, usages[tag], failures)
        counts = runs[tag].get("counts") if isinstance(runs[tag].get("counts"), dict) else {}
        extras[tag] = {k:counts[k]-FIXED[k] for k in FIXED if finite(counts.get(k)) and counts[k] > FIXED[k]}
        if cats[tag] is not None:
            check_scans(tag, cats[tag], failures)
            notes[tag] = check_warm(tag, runs[tag], cats[tag], failures, investigations)
            peak = runs[tag]["heap"]["peak"]
            if runs[tag]["counts"].get("walk_unreconciled"): investigations.append({"tag":tag,"detail":f"{runs[tag]['counts']['walk_unreconciled']} roster walk(s)/pages did not reconcile (incomplete, orphan or row mismatch); see counts"})
            if peak["distance_ms"] > 1000: investigations.append({"tag":tag,"detail":f"no Go sample within 1 s of the kernel WS peak at {runs[tag]['first_peak_ms']} ms (nearest {peak['distance_ms']} ms away)"})
    summary.update({"usages":usages,"usage_counts":ucounts,"anomalies":notes,"extras":extras,"failed_gates":failures,"investigations":investigations})
    if any(cats[tag] is None for tag in LABELS):
        save(root, summary)
        print("evidence incomplete; medians withheld:", file=sys.stderr)
        show_problems(failures, investigations); return 2
    if len({json.dumps(usages[tag], sort_keys=True) for tag in LABELS}) != 1: failures.append({"gate":"usage exact","detail":"ram.usage differs across launches: "+json.dumps(usages, sort_keys=True)})
    for key in ("today","period","plans","commands","unfinished","both"):
        values = {tag:runs[tag]["counts"].get(key) for tag in LABELS}
        if len(set(map(str, values.values()))) != 1:
            investigations.append({"key":f"counts.{key}","detail":"comparable workload differs across launches, not normalized: "+json.dumps(values, sort_keys=True)})
    medians, gates = compare(runs, keys, failures, investigations)
    pairs = pair_deltas(runs, keys)
    summary.update({"medians":medians,"gates":gates,"pairs":pairs})
    save(root, summary)
    report(runs, medians, pairs, cats, notes, usages, extras)
    show_problems(failures, investigations)
    print(f"summary: {root/'summary.json'}")
    if failures: return 2
    return 1 if investigations else 0

if __name__ == "__main__":
    sys.exit(main(sys.argv))
