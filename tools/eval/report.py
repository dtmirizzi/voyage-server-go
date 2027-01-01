#!/usr/bin/env python3
"""Read a run's results and print the numbers: differential outcomes per kind of thing, with
noise and release attribution taken out, Java code exercised, the static surface, clusters of
differences, and random samples of each class to check by hand.

Usage: report.py <work directory> [seed]. Writes out/report.md, out/clusters.md, out/samples.md."""
import collections, json, os, random, re, sys
import xml.etree.ElementTree as ET

WORK = sys.argv[1]
OUT = f"{WORK}/out"
SEED = int(sys.argv[2]) if len(sys.argv) > 2 else 1

def load(name):
    path = f"{OUT}/{name}"
    if not os.path.exists(path):
        return None
    rows = []
    with open(path) as f:
        for line in f:
            try:
                rows.append(json.loads(line))
            except ValueError:
                pass  # a line cut short by a stop
    return rows

# Notices a server sends to everyone on it reach whichever other scenario is logged in at
# that moment: what another player did is not a difference.
def crosstalk(d):
    text = (d.get("java") or "") + (d.get("go") or "")
    op = text.split(" ", 1)[0]
    logged_in = "686173206c6f6767656420696e"  # " has logged in"
    other_name = "4576"  # the fixtures' names begin "Ev"
    # the two servers have not been up equally long
    if "686173206265656e206f6e6c696e6520666f72" in text:  # "has been online for"
        return True
    return (op == "SCRIPT_PROGRESS_MESSAGE" and logged_in in text
            or d["kind"] in ("extra", "missing") and op == "SERVERMESSAGE" and other_name in text)

def key(d):
    return (d["step"], d["kind"], d["what"])

results = load("results.jsonl") or []
# scenarios run again after a correction to the harness replace the first answer
rerun = {r["ID"]: r for r in load("rerun.jsonl") or []}
results = [rerun.get(r["ID"], r) for r in results]
aa = {r["ID"]: {key(d) for d in r["Diffs"] or []} for r in load("aa.jsonl") or []}
prevrows = load("prev.jsonl")
prev = {r["ID"]: r for r in prevrows or []}

out = []
def say(s=""):
    out.append(s)

def pct(a, b):
    return f"{100 * a / b:.1f}%" if b else "-"

# ---- differential ----
for r in results:
    r["real"], r["noise"] = [], 0
    for d in r["Diffs"] or []:
        if crosstalk(d):
            r["noise"] += 1
            continue
        if key(d) in aa.get(r["ID"], ()):
            r["noise"] += 1
            continue
        p = prev.get(r["ID"])
        if p is None or p.get("Errors"):
            d["origin"] = "unknown"
        else:
            d["origin"] = "before" if key(d) in {key(x) for x in p["Diffs"] or []} else "release"
        r["real"].append(d)
    r["state"] = "differs" if r["real"] else "error" if r["Errors"] else "noise-only" if r["noise"] else "equal"

def unit(r):
    p = r["ID"].split("/")
    g = r["Group"]
    if g in ("opcode", "command", "quest", "questscript", "portal", "reactor", "npc"):
        return p[1]
    if g == "mapscript":
        return "/".join(p[1:])
    return r["ID"]

say("## Differential results\n")
say("A unit is one opcode, command, NPC, quest, portal script and so on; it differs if any of its scenarios does.\n")
say("| kind | units run | equal | differ | noise only | harness error | scenarios |")
say("|---|---|---|---|---|---|---|")
groups = collections.defaultdict(lambda: collections.defaultdict(list))
for r in results:
    groups[r["Group"]][unit(r)].append(r)
tot = collections.Counter()
for g, units in sorted(groups.items()):
    c = collections.Counter()
    for rs in units.values():
        states = {r["state"] for r in rs}
        for s in ("differs", "error", "noise-only", "equal"):
            if s in states:
                c[s] += 1
                break
    tot.update(c)
    say(f"| {g} | {len(units)} | {c['equal']} ({pct(c['equal'], len(units))}) | {c['differs']} ({pct(c['differs'], len(units))}) "
        f"| {c['noise-only']} | {c['error']} | {sum(len(v) for v in units.values())} |")
n = sum(tot.values())
say(f"| **all** | {n} | {tot['equal']} ({pct(tot['equal'], n)}) | {tot['differs']} ({pct(tot['differs'], n)}) | {tot['noise-only']} | {tot['error']} | {len(results)} |")

# finer grain where one scenario holds many things
say("\nWithin the sweeps (one step is one map entered, item used or skill cast):\n")
steps = collections.defaultdict(set)
for r in results:
    for d in r["real"]:
        m = re.match(r"(map|item|cast|sp):(\d+)", d["step"])
        if m:
            steps[(r["Group"], m.group(1))].add(m.group(2))
for (g, k), v in sorted(steps.items()):
    say(f"- {g}: {len(v)} distinct `{k}:` steps differ")

diffs = [d for r in results for d in r["real"]]
say("\n## Where the differences come from\n")
say("Each differing scenario was also run with the Java server as it was before the upstream release in the second seat.\n")
c = collections.Counter()
for r in results:
    if r["real"]:
        o = {d["origin"] for d in r["real"]}
        c["only the release" if o == {"release"} else "only older" if o == {"before"} else "both" if o >= {"release", "before"} else "not attributed"] += 1
say("| differing scenarios | count |")
say("|---|---|")
for k, v in c.most_common():
    say(f"| {k} | {v} |")
say(f"\nNoise (also differs between two Java servers): {sum(r['noise'] for r in results)} differences removed; "
    f"{sum(r['Flaky'] for r in results)} did not repeat; {sum(r['Baseline'] for r in results)} database differences already shown by logging in alone.")

# Two causes reach nearly every scenario and would hide how much else differs: the second
# foothold of a monster, and the storage row logging in leaves.
def everywhere(d):
    j, g = d.get("java") or "", d.get("go") or ""
    if d["what"] in ("SPAWN_MONSTER", "SPAWN_MONSTER_CONTROL") and d["kind"] == "content" and len(j) == len(g):
        return all(b == "0" for a, b in zip(j, g) if a != b)
    return d["what"] == "storages"

say("\nWithout the two causes that reach almost everything (the monster's second foothold and the storage row):\n")
say("| kind | units run | differ for some other reason |")
say("|---|---|---|")
alln = alld = 0
for g, units in sorted(groups.items()):
    d = sum(any(not everywhere(x) for r in rs for x in r["real"]) for rs in units.values())
    alln, alld = alln + len(units), alld + d
    say(f"| {g} | {len(units)} | {d} ({pct(d, len(units))}) |")
say(f"| **all** | {alln} | {alld} ({pct(alld, alln)}) |")

# ---- clusters ----
def signature(r, d):
    step = re.sub(r"\d+", "N", d["step"].split("@")[0])
    what = re.sub(r"\d+", "N", d["what"])
    return (d["kind"], what, r["Group"], step if r["Group"] in ("flow", "login") else "")

clusters = collections.defaultdict(list)
for r in results:
    seen = set()
    for d in r["real"]:
        s = signature(r, d)
        if s not in seen:
            seen.add(s)
            clusters[s].append((r, d))
cl = ["| scenarios | origin | group | kind | what | example | step | java | go |", "|---|---|---|---|---|---|---|---|---|"]
for s, v in sorted(clusters.items(), key=lambda kv: -len(kv[1])):
    r, d = v[0]
    origin = "/".join(sorted({x["origin"] for _, x in v}))
    cell = lambda t: (t or "").replace("|", "¦")[:220]
    cl.append(f"| {len(v)} | {origin} | {r['Group']} | {d['kind']} | {cell(d['what'])[:60]} | {r['ID']} | {d['step']} | {cell(d.get('java'))} | {cell(d.get('go'))} |")
open(f"{OUT}/clusters.md", "w").write("\n".join(cl) + "\n")
say(f"\nDistinct difference signatures: {len(clusters)} (see clusters.md; one cause can make several).")

# ---- Java code exercised ----
surface = json.load(open(f"{OUT}/surface.json"))
javadoc = json.load(open(f"{OUT}/java.json"))
M = {m["id"]: m for m in javadoc["methods"]}

def coverage(name):
    path = f"{OUT}/{name}.xml"
    if not os.path.exists(path):
        return None
    lines = {}
    for pkg in ET.parse(path).getroot().iter("package"):
        for sf in pkg.findall("sourcefile"):
            f = f"{pkg.get('name')}/{sf.get('name')}"
            for ln in sf.findall("line"):
                lines[(f, int(ln.get("nr")))] = (int(ln.get("ci")), int(ln.get("mb")), int(ln.get("cb")))
    return lines

every, clean = coverage("all"), coverage("clean")
partial = every is None and clean is not None
if partial:  # only the agreeing scenarios were replayed: nothing is known about the others
    every = clean
method_class = {}
if every and clean is not None:
    by_file = collections.defaultdict(list)
    for (f, nr) in every:
        by_file[f].append(nr)
    reachable_lines = set()
    for i in surface["reachable"]:
        m = M[i]
        if m["kind"] == "clinit":
            continue
        for nr in by_file.get(m["file"], ()):
            if m["start"] <= nr <= m["end"]:
                reachable_lines.add((m["file"], nr))
    total = len(reachable_lines)
    ran = sum(every[k][0] > 0 for k in reachable_lines)
    ok = sum(clean.get(k, (0, 0, 0))[0] > 0 for k in reachable_lines)
    br = sum(every[k][1] + every[k][2] for k in reachable_lines)
    brr = sum(every[k][2] for k in reachable_lines)
    brc = sum(clean.get(k, (0, 0, 0))[2] for k in reachable_lines)
    say("\n## Java code the scenarios ran (JaCoCo)\n")
    if partial:
        n_clean = len(load("clean.jsonl") or [])
        say(f"Lower bound: only {n_clean} agreeing scenarios were replayed for this, and no differing ones, so 'ran at all' and 'never ran' mean 'in those'.\n")
    say("Denominator: lines and branches of methods reachable from an entry point. 'In agreeing scenarios' means run by a scenario whose packets and rows matched.\n")
    say("| | reachable | ran at all | ran in agreeing scenarios |")
    say("|---|---|---|---|")
    say(f"| lines | {total} | {ran} ({pct(ran, total)}) | {ok} ({pct(ok, total)}) |")
    say(f"| branches | {br} | {brr} ({pct(brr, br)}) | {brc} ({pct(brc, br)}) |")
    for i in surface["reachable"]:
        m = M[i]
        if m["kind"] != "method":
            continue
        ls = [(m["file"], nr) for nr in by_file.get(m["file"], ()) if m["start"] <= nr <= m["end"]]
        if not ls:
            continue
        missing = surface["methods"].get(i, {}).get("missing_evidence")
        a = sum(every[k][0] > 0 for k in ls)
        g = sum(clean.get(k, (0, 0, 0))[0] > 0 for k in ls)
        full = g == len(ls) and all(clean.get(k, (0, 0, 0))[2] == every[k][1] + every[k][2] for k in ls)
        if full:
            c = "verified"
        elif missing:
            c = "static: names what Go nowhere names"
        elif g:
            c = "partly verified"
        elif a:
            c = "ran only where the servers differed"
        else:
            c = "unverified (never ran)"
        method_class[i] = c
    counts = collections.Counter(method_class.values())
    nm = len(method_class)
    say("\n## Reachable Java methods by class of evidence\n")
    say("| class | methods | share |")
    say("|---|---|---|")
    for k in ("verified", "partly verified", "ran only where the servers differed", "static: names what Go nowhere names", "unverified (never ran)"):
        say(f"| {k} | {counts[k]} | {pct(counts[k], nm)} |")
    say(f"| **total** | {nm} | |")

if os.path.exists(f"{OUT}/go.cov"):
    blocks = {}
    for line in open(f"{OUT}/go.cov").read().splitlines()[1:]:
        loc, stmts, count = line.rsplit(" ", 2)
        if "/internal/testclient/" in loc or "/internal/loadgen/" in loc or "/internal/parity/" in loc:
            continue
        blocks[loc] = (int(stmts), max(int(count), blocks.get(loc, (0, 0))[1]))
    t = sum(s for s, _ in blocks.values())
    h = sum(s for s, c in blocks.values() if c)
    say(f"\nGo statements run by the same scenarios: {h} of {t} ({pct(h, t)}).")

# ---- static surface ----
say("\n## Static surface: does the Go server have it at all\n")
say("A name or a number found in Go is not evidence of behaviour; one found nowhere is evidence of absence.\n")
say("| unit | in reachable Java | found nowhere in Go |")
say("|---|---|---|")
for k, v in surface["units"].items():
    say(f"| {k} | {v['total']} | {len(v['missing'])} |")
say(f"\nReachable methods: {len(surface['methods'])} of {surface['all_methods']} methods and lambdas in the source.")
for k, v in surface["units"].items():
    if v["missing"]:
        say(f"\n<details><summary>{k}: {len(v['missing'])} not found</summary>\n\n{', '.join(v['missing'])}\n\n</details>")

open(f"{OUT}/report.md", "w").write("\n".join(out) + "\n")
print("\n".join(x for x in out if not x.startswith("\n<details>")))

# ---- samples to check by hand ----
rng = random.Random(SEED)
smp = []
by = collections.defaultdict(list)
for i, c in method_class.items():
    by[c].append(i)
for c, ids in sorted(by.items()):
    smp.append(f"\n## {c}")
    for i in rng.sample(sorted(ids), min(12, len(ids))):
        m = M[i]
        smp.append(f"- {i} ({m['file']}:{m['start']}-{m['end']}) {surface['methods'].get(i, {}).get('missing_evidence', '')}")
smp.append("\n## differing scenarios")
dif = [r for r in results if r["real"]]
for r in rng.sample(dif, min(20, len(dif))):
    smp.append(f"- {r['ID']}: {[(d['step'], d['kind'], d['what'], d['origin']) for d in r['real'][:4]]}")
open(f"{OUT}/samples.md", "w").write("\n".join(smp) + "\n")
