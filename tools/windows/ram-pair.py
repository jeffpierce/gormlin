#!/usr/bin/env python3
"""Pair the six seeded RAM launches b1,c1,c2,b2,b3,c3 from evidence alone."""
import json, statistics, sys
from pathlib import Path
from ram_read import read

LABELS = ("b1","c1","c2","b2","b3","c3"); BASELINE = ("b1","b2","b3"); CANDIDATE = ("c1","c2","c3")
PAIRS = tuple(zip(LABELS, LABELS[1:])); GIB = 1 << 30
NUMERIC = ("peak_ws","peak_private","first_ws","first_private","work_ws","work_private",
           "settled_ws","settled_private","cpu_s","allocs","gc_cpu_s","cycles","start_ms",
           "done_ms","replay_ms","child_load_ms","command_index_ms","child_index_ms",
           "jobs_p95_ms","usage_p95_ms","roster_p95_ms","refusal_p95_ms","observation_p95_ms")
LANES = ("jobs_p95_ms","usage_p95_ms","roster_p95_ms","refusal_p95_ms","observation_p95_ms")
LATENCY = ("cpu_s","gc_cpu_s","start_ms","done_ms") + LANES
COUNTS = ("today","period","plans","commands","unfinished","roster_pages","full_walks","hot","both")
# Scripted fixed counts from the hosted shell; stock extras beyond them are
# reported, never normalized away, and never counted as missing.
FIXED = {"today":120,"period":120,"plans":120,"commands":60,"unfinished":60,"hot":20,"both":2}
USAGE = ("today_attempts","valued_attempts","unpriced_attempts","providers","sessions","agents",
         "plan_attempts","plan_unpriced","plan_coverage","plan_spend","estimated_attempts",
         "estimated_spend","api_equivalent_attempts","api_equivalent_spend")
MONEY = ("plan_spend","estimated_spend","api_equivalent_spend"); HEAP = ("60","180","360","last")
METRICS = ("live","heap","unused","free","released","total","allocs","cycles","gc_cpu")
SCAN_NUM = ("start_ms","end_ms","listed","read","kept","not_kept")
PAGE = ("end_ms","elapsed_ms","job_files_known","job_files_read","child_bodies_decoded",
        "row_job_files_opened","inventory_source")

def finite(v):
    return isinstance(v,(int,float)) and not isinstance(v,bool) and v == v and abs(v) != float("inf")

def pct(b, v):
    return None if not b else (v-b)/b*100.0

def drop(b, v):
    return None if not b else (b-v)/b

def save(root, summary):
    (root/"summary.json").write_text(json.dumps(summary, indent=2, sort_keys=True, default=str)+"\n", encoding="utf-8")

def usage_fields(u):
    return {} if not isinstance(u,dict) else {str(k).removeprefix("ui."):v for k,v in u.items()}

def numeric_keys(runs):
    keys = set().union(*(k for r in runs.values() if isinstance(r,dict) for k,v in r.items() if finite(v)))
    return [k for k in sorted(keys) if all(isinstance(r,dict) and finite(r.get(k)) for r in runs.values())]

def fail(failures, tag, gate, detail):
    failures.append({"tag":tag,"gate":gate,"detail":detail})

def categories(run):
    scans = run["scans"]
    return {"hot":[s for s in scans if s["archive"] is False and s["caller"].endswith(".workerRosterOrigins")],
            "full":[s for s in scans if s["archive"] is True],
            "both":[s for s in scans if s["caller"].endswith(".retainedRefusals")],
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
    for k in LANES:
        if run.get(k) is None: fail(failures,tag,"lanes",f"{k} missing; the five successful lanes did not all report"); ok = False
    for k in HEAP:
        s = run["heap"].get(k)
        if not isinstance(s,dict) or not all(finite(s.get(n)) for n in ("elapsed_ms",)+METRICS):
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
    out = []
    for i in range(len(scans)):
        for j in range(i+1, len(scans)):
            a, b = scans[i], scans[j]
            if a["start_ms"] <= b["end_ms"]+1 and b["start_ms"] <= a["end_ms"]+1:
                out.append({"a":i,"b":j,"start_ms":max(a["start_ms"],b["start_ms"]),"end_ms":min(a["end_ms"],b["end_ms"]),
                            "a_caller":a["caller"],"b_caller":b["caller"],"a_archive":a["archive"],"b_archive":b["archive"]})
    return out

def match_page(scan, roster):
    found = [p for p in roster if p["job_files_known"] == scan["listed"] and p["job_files_read"] == scan["read"]
             and p["end_ms"]-p["elapsed_ms"]-1 <= scan["start_ms"] and scan["end_ms"] <= p["end_ms"]+1]
    if len(found) == 1: return found[0], ""
    if not found: return None, f"no fresh roster page contains scan {scan['start_ms']}-{scan['end_ms']} ms listed={scan['listed']} read={scan['read']}"
    return None, f"{len(found)} fresh roster pages match one warm scan; ambiguous"

def check_warm(tag, run, cat, failures, investigations):
    scans = run["scans"]; order = {id(s):i for i,s in enumerate(scans)}
    pairs = overlaps(scans); touched = {p["a"] for p in pairs} | {p["b"] for p in pairs}
    warm = cat["hot"][1:]; clean = 0
    for scan in warm if tag in CANDIDATE else []:
        index = order[id(scan)]; contended = index in touched
        if tag in CANDIDATE and not contended and scan["read"] != 0:
            failures.append({"tag":tag,"gate":"warm reads","detail":f"uncontended warm scan {index} read {scan['read']} job files, expected 0"})
        page, why = match_page(scan, cat["roster"])
        if page is None:
            investigations.append({"tag":tag,"scan":index,"detail":why}); continue
        if tag in CANDIDATE:
            for name in ("child_bodies_decoded","row_job_files_opened"):
                if page[name] != 0:
                    failures.append({"tag":tag,"gate":"warm page","detail":f"warm page ending {page['end_ms']} ms {name}={page[name]}, expected 0"})
        if not contended and scan["read"] == 0 and page["child_bodies_decoded"] == 0 and page["row_job_files_opened"] == 0:
            clean += 1
    if tag in CANDIDATE:
        if len(warm) < 2:
            failures.append({"tag":tag,"gate":"warm inventories","detail":f"{len(warm)} warm hot inventories, expected >=2"})
        if clean < 2:
            failures.append({"tag":tag,"gate":"warm reuse","detail":f"{clean} uncontended warm inventories with zero reads, decodes and row opens, expected >=2"})
        for scan in warm:
            if "checked" not in scan:
                investigations.append({"tag":tag,"scan":order[id(scan)],"detail":"warm hot scan lacks checked; reuse cannot be confirmed"})
            elif scan["checked"] is not True:
                failures.append({"tag":tag,"gate":"warm checked","detail":f"warm scan {order[id(scan)]} checked={scan['checked']!r}, expected true"})
    bothhome = [p for p in pairs if ".retainedRefusals" in (p["a_caller"], p["b_caller"])]
    is_hot = lambda p: (p["a_caller"].endswith(".workerRosterOrigins") and p["a_archive"] is False) or (p["b_caller"].endswith(".workerRosterOrigins") and p["b_archive"] is False)
    return {"overlaps":pairs,"both_home_overlaps":bothhome,"full_overlaps":len([p for p in pairs if p["a_archive"] or p["b_archive"]]),
            "hot_overlaps":len([p for p in pairs if is_hot(p)]),"clean_warm":clean}

def check_usage(tag, fields, failures):
    missing = [k for k in USAGE if k not in fields]
    if missing:
        failures.append({"tag":tag,"gate":"usage","detail":"ram.usage lacks "+", ".join(missing)})
    if fields.get("plan_coverage") != "complete":
        failures.append({"tag":tag,"gate":"usage","detail":f"plan_coverage={fields.get('plan_coverage')!r}, expected 'complete'"})
    for k, low in (("today_attempts",1),("valued_attempts",1),("providers",1),("sessions",1),("agents",1),
                   ("plan_attempts",1),("estimated_attempts",1),("api_equivalent_attempts",1),
                   ("unpriced_attempts",0),("plan_unpriced",0)):
        if not finite(fields.get(k)) or fields[k] < low:
            failures.append({"tag":tag,"gate":"usage","detail":f"ram.usage {k} is not a count >= {low}"})
    for k in MONEY:
        value = fields.get(k)
        try: money = float(value)
        except (TypeError, ValueError): money = 0.0
        if not isinstance(value,str) or money <= 0:
            failures.append({"tag":tag,"gate":"usage","detail":f"ram.usage {k}={value!r} is not a positive money string"})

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
            change = drop(base,cand); ok = change is not None and change >= minimum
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

def report(runs, medians, pairs, cats, notes, usages):
    print("per-launch values (memory bytes; *_ms ms; cpu/gc seconds; allocs/cycles counts):")
    print("field".ljust(20)+"".join(t.rjust(15) for t in LABELS)+"b median".rjust(18)+"c median".rjust(18)+"delta".rjust(15)+"%".rjust(10))
    for key, item in medians.items():
        cells = "".join(f"{runs[t][key]:>15,.0f}" for t in LABELS)
        shown = "-" if item["percent"] is None else f"{item['percent']:+.1f}%"
        print(f"{key:20}{cells}{item['baseline']:>18,.0f}{item['candidate']:>18,.0f}{item['delta']:>+15,.0f}{shown:>10}")
    print("per-pair deltas (adjacent launches; no averaging across launches):")
    for row in pairs:
        print(f" {row['from']}->{row['to']}: "+" ".join(f"{k} {v['delta']:+,.0f}"+("" if v["percent"] is None else f" ({v['percent']:+.1f}%)") for k,v in row["keys"].items()))
    print("heap samples (Go runtime, nearest sample; bytes, never summed):")
    for t in LABELS:
        for key in HEAP:
            s = runs[t]["heap"][key]
            print(f" {t} heap {key}s "+" ".join(f"{n}={s.get(n)}" for n in METRICS+("elapsed_ms",)))
    print("counts (commands is state='' only; stock shell extras kept and reported, never normalized):")
    for t in LABELS:
        counts = runs[t]["counts"]
        extras = {k:counts[k]-FIXED[k] for k in FIXED if finite(counts.get(k)) and counts[k] > FIXED[k]}
        print(f" {t}: "+" ".join(f"{k}={counts.get(k)}" for k in COUNTS)+(f" extras={json.dumps(extras, sort_keys=True)}" if extras else ""))
    print("child scans (hot = .workerRosterOrigins archive=false; both-home = .retainedRefusals):")
    for t in LABELS:
        cat = cats.get(t)
        if cat is None:
            print(f" {t}: scans unusable; see failed gates"); continue
        groups = {}
        for s in runs[t]["scans"]:
            label = f"{s['caller']}|archive={s['archive']}"; groups[label] = groups.get(label,0)+1
        note = notes[t]
        print(f" {t}: hot={len(cat['hot'])} warm={max(0,len(cat['hot'])-1)} full5095={len([s for s in cat['full'] if s['listed']==5095])} refusals={len(cat['both'])} clean_warm={note['clean_warm']} overlaps={len(note['overlaps'])} both_home_overlaps={len(note['both_home_overlaps'])} full_overlaps={note['full_overlaps']} hot_overlaps={note['hot_overlaps']}")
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
    if len(argv) != 2:
        print("usage: ram-pair.py <evidence-root>", file=sys.stderr); return 2
    root = Path(argv[1])
    if not root.is_dir():
        print(f"evidence root not found: {root}", file=sys.stderr); return 2
    runs, errors = {}, []
    for tag in LABELS:
        try: runs[tag] = read(root, tag)
        except Exception as exc:  # reported with its cause, never hidden
            errors.append({"tag":tag,"error":f"{type(exc).__name__}: {exc}"})
    summary = {"root":str(root),"labels":list(LABELS),"runs":runs,"errors":errors,
               "failed_gates":[],"investigations":[],"anomalies":{},"medians":{},"gates":[],"pairs":[]}
    if errors:
        save(root, summary)
        print("evidence incomplete; no medians are reported:", file=sys.stderr)
        for item in errors: print(f" read failed: {item['tag']}: {item['error']}", file=sys.stderr)
        print(f"summary: {root/'summary.json'}"); return 2
    failures, investigations, notes, cats, usages = [], [], {}, {}, {}
    keys = numeric_keys(runs)
    for tag in LABELS:
        cats[tag] = check_run(tag, runs[tag], failures)
        record = runs[tag]
        usages[tag] = usage_fields(record.get("usage") if isinstance(record,dict) else {})
        check_usage(tag, usages[tag], failures)
        if cats[tag] is not None:
            check_scans(tag, cats[tag], failures)
            notes[tag] = check_warm(tag, runs[tag], cats[tag], failures, investigations)
    extras = {}
    for tag in LABELS:
        counts = runs[tag].get("counts") if isinstance(runs[tag],dict) else None
        extras[tag] = {k:counts[k]-FIXED[k] for k in FIXED if isinstance(counts,dict) and finite(counts.get(k)) and counts[k] > FIXED[k]}
    summary.update({"usages":usages,"anomalies":notes,"extras":extras,
                    "failed_gates":failures,"investigations":investigations})
    if any(cats[tag] is None for tag in LABELS):
        save(root, summary)
        print("evidence incomplete; medians withheld:", file=sys.stderr)
        show_problems(failures, investigations); return 2
    texts = {tag:json.dumps(usages[tag], sort_keys=True) for tag in LABELS}
    if len(set(texts.values())) != 1:
        failures.append({"gate":"usage exact","detail":"ram.usage differs across launches: "+json.dumps(usages, sort_keys=True)})
    for key in ("today","period","plans","commands","unfinished"):
        values = {tag:runs[tag]["counts"].get(key) for tag in LABELS}
        if len(set(map(str, values.values()))) != 1:
            investigations.append({"key":f"counts.{key}","detail":"comparable workload differs across launches, not normalized: "+json.dumps(values, sort_keys=True)})
    medians, gates = compare(runs, keys, failures, investigations)
    pairs = pair_deltas(runs, keys)
    summary.update({"medians":medians,"gates":gates,"pairs":pairs})
    save(root, summary)
    report(runs, medians, pairs, cats, notes, usages)
    show_problems(failures, investigations)
    print(f"summary: {root/'summary.json'}")
    if failures: return 2
    return 1 if investigations else 0

if __name__ == "__main__":
    sys.exit(main(sys.argv))
