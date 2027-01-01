#!/usr/bin/env python3
"""Join the Java and Go surfaces: what the Java server can do, what of it is reachable, and
what mechanical evidence there is that the Go server does it too. Writes out/surface.json."""
import collections, glob, json, os, re, sys

WORK = sys.argv[1]
ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", ".."))
J = json.load(open(f"{WORK}/out/java.json"))
G = json.load(open(f"{WORK}/out/go.json"))
M = {m["id"]: m for m in J["methods"]}
SPEC = f"{WORK}/spec/apps/Voyage-Server"

# ---- Java call graph, virtual calls widened to every override ----
supers = J["supers"]
subs = collections.defaultdict(set)
for c, ps in supers.items():
    for p in ps:
        subs[p].add(c)

def descendants(c, seen=None):
    seen = set() if seen is None else seen
    for s in subs.get(c, ()):
        if s not in seen:
            seen.add(s)
            descendants(s, seen)
    return seen

def ancestors(c, seen=None):
    seen = set() if seen is None else seen
    for s in supers.get(c, ()):
        if s not in seen:
            seen.add(s)
            ancestors(s, seen)
    return seen

desc = {c: descendants(c) for c in supers}
cache = {}

def targets(ref):
    if ref in cache:
        return cache[ref]
    cls, _, sig = ref.partition("#")
    out = set()
    if ref in M:
        out.add(ref)
    elif not sig.startswith("<"):
        for a in ancestors(cls):  # inherited
            if f"{a}#{sig}" in M:
                out.add(f"{a}#{sig}")
    if not sig.startswith("<"):
        for d in desc.get(cls, ()):
            if f"{d}#{sig}" in M:
                out.add(f"{d}#{sig}")
    cache[ref] = out
    return out

def closure(roots):
    seen, todo = set(), [r for x in roots for r in targets(x)]
    while todo:
        i = todo.pop()
        if i in seen:
            continue
        seen.add(i)
        m = M[i]
        for c in m["calls"] + m["scheduled"]:
            todo.extend(t for t in targets(c) if t not in seen)
    return seen

by_cls = collections.defaultdict(list)
for m in J["methods"]:
    by_cls[m["cls"]].append(m)

def methods_named(cls, name):
    out = []
    for c in [cls] + sorted(ancestors(cls)):
        out += [m["id"] for m in by_cls.get(c, []) if m["name"] == name]
    return out

# ---- entry points ----
entries = collections.OrderedDict()
handlers = {}
for r in J["registrations"]["handler"]:
    f = r.split("\t")
    handlers[f[0].replace("RecvOpcode.", "")] = f[2]
entries["opcode"] = {op: methods_named(c, "handlePacket") + methods_named(c, "validateState") for op, c in handlers.items()}
commands = {}
for r in J["registrations"]["command"]:
    f = r.split("\t")
    for name in re.findall(r'"([^"]+)"', f[0]):
        commands.setdefault(name, methods_named(f[2], "execute"))
entries["command"] = commands
scheduled = {}
for m in J["methods"]:
    for s in m["scheduled"]:
        scheduled[f"{m['id']} -> {s}"] = [s]
entries["scheduled"] = scheduled

# script-callable: what the scripts call, on the objects they are handed
BIND = {"cm": "scripting.npc.NPCConversationManager", "qm": "scripting.quest.QuestActionManager",
        "pi": "scripting.portal.PortalPlayerInteraction", "rm": "scripting.reactor.ReactorActionManager",
        "em": "scripting.event.EventManager", "eim": "scripting.event.EventInstanceManager",
        "ms": "scripting.map.MapScriptMethods", "im": "scripting.item.ItemScriptMethods"}
scripts = {p: open(p, errors="replace").read() for p in glob.glob(f"{SPEC}/scripts/**/*.js", recursive=True)}
direct, anyname = collections.Counter(), collections.Counter()
for src in scripts.values():
    src = re.sub(r"//.*|/\*.*?\*/", "", src, flags=re.S if False else 0)
    for var, name in re.findall(r"\b(cm|qm|pi|rm|em|eim|ms|im)\.(\w+)\s*\(", src):
        direct[(var, name)] += 1
    for name in re.findall(r"\)\s*\.(\w+)\s*\(", src):
        anyname[name] += 1
script_api = {}
for (var, name), n in direct.items():
    cls = BIND[var]
    if cls not in supers:
        continue
    ms = methods_named(cls, name)
    if ms:
        script_api[f"{var}.{name}"] = ms
EXPOSED = ("scripting.", "client.Character", "client.Client", "server.maps.", "server.life.", "net.server.world.",
           "net.server.guild.", "net.server.channel.Channel", "server.expeditions.", "server.partyquest.",
           "client.inventory.", "server.events.", "net.server.Server")
chained = {}
for name, n in anyname.items():
    ids = [m["id"] for m in J["methods"] if m["name"] == name and m["public"] and m["cls"].startswith(EXPOSED)]
    if ids:
        chained["*." + name] = ids
entries["script"] = script_api
entries["script-chained"] = chained
admin = [m["id"] for m in J["methods"] if m["cls"].startswith("net.server.admin.") and m["name"] in ("handle", "route", "main", "start")]
boot = [m["id"] for m in J["methods"] if m["cls"] in ("net.server.Server",) and m["name"] in ("main", "init")]
netty = [m["id"] for m in J["methods"] if m["name"] in
         ("channelRead", "channelActive", "channelInactive", "userEventTriggered", "exceptionCaught", "decode", "encode", "initChannel")]
entries["lifecycle"] = {"boot": boot, "network": netty, "admin": admin}

reach = closure([i for group in entries.values() for ids in group.values() for i in ids])

# ---- evidence of absence: what a Java method names that the Go server names nowhere ----
gfuncs = G["funcs"].values()
g_nums = {n for f in gfuncs for n in f["nums"]}
g_strs = {s for f in gfuncs for s in f["strs"]}
g_text = "\n".join(sorted(g_strs)).lower()
g_send = {s for f in gfuncs for s in f["send"]}
g_cfg_used = {c for f in gfuncs if not f["file"].startswith("internal/config/") for c in f["config"]}

def distinctive_num(n):
    v = int(n)
    if abs(v) < 1000:
        return False
    a = abs(v)
    return not (a & (a - 1) == 0 or a & (a + 1) == 0 or a % 1000 == 0 and a < 100000 or a in (86400, 3600000, 86400000, 604800000))

def evidence(m):
    miss, have = [], 0
    for n in m["nums"]:
        if distinctive_num(n):
            if n in g_nums:
                have += 1
            else:
                miss.append("num " + n)
    for s in m["send"]:
        if s in g_send:
            have += 1
        else:
            miss.append("send " + s)
    return miss, have

# config: yaml key -> Go field
tags = {}
for p in glob.glob(f"{ROOT}/internal/config/*.go"):
    for field, key in re.findall(r'^\s*(\w+)\s+[^`\n]*`yaml:"(\w+)', open(p).read(), re.M):
        tags.setdefault(key, set()).add(field)

def classify_set(java, have):
    miss = sorted(set(java) - set(have))
    return {"total": len(set(java)), "missing": miss}

jr = [M[i] for i in reach]
config = sorted({c for m in jr for c in m["config"] if c.isupper() or "_" in c})
send = sorted({s for m in jr for s in m["send"]})
data = sorted({d for m in jr for d in m["data"] if re.fullmatch(r"[A-Za-z][\w/.]*", d)})
g_parts = {p for s in g_strs for p in re.split(r"[/.]", s)} | g_strs

SQL = re.compile(r"\b(INSERT\s+(?:IGNORE\s+)?INTO|UPDATE|DELETE\s+FROM|REPLACE\s+INTO)\s+`?(\w+)`?", re.I)

def writes(strs):
    out = set()
    for s in strs:
        for verb, table in SQL.findall(s):
            out.add((verb.split()[0].upper(), table.lower()))
    return out

jw = writes(s for m in jr for s in m["strs"])
gw = writes(g_strs)
jt = {t for _, t in jw}
gt = {t for _, t in gw}

sql_methods = [m for m in jr if writes(m["strs"])]

units = {
    "opcode": {"total": len(handlers), "missing": sorted(set(handlers) - set(G["opcodes"]))},
    "command": {"total": len(commands), "missing": sorted(c for c in commands if c not in g_strs)},
    "script (cm./qm./pi./...)": {"total": len(script_api), "missing": sorted(k for k in script_api if k.split(".")[1] not in g_strs)},
    "script (chained names)": {"total": len(chained), "missing": sorted(k for k in chained if k[2:] not in g_strs)},
    "send opcode": classify_set(send, g_send),
    "config key": {"total": len(config), "missing": sorted(c for c in config if not tags.get(c, set()) & g_cfg_used)},
    "table written": classify_set(jt, gt),
    "table+verb written": classify_set([f"{v} {t}" for v, t in jw], [f"{v} {t}" for v, t in gw]),
    "game data field": classify_set(data, g_parts),
    "admin route": classify_set([s for m in jr if m["cls"].startswith("net.server.admin") for s in m["strs"] if s.startswith("/")],
                                g_strs),
}

meth = {}
for i in reach:
    m = M[i]
    if m["kind"] == "clinit":
        continue
    miss, have = evidence(m)
    meth[i] = {"file": m["file"], "start": m["start"], "end": m["end"], "branches": m["branches"],
               "missing_evidence": miss, "present_evidence": have}

json.dump({"units": units, "methods": meth, "reachable": sorted(reach),
           "all_methods": sum(m["kind"] != "clinit" for m in J["methods"]),
           "entries": {k: len(v) for k, v in entries.items()},
           "opcode_closure": {op: sorted(closure(ids)) for op, ids in entries["opcode"].items()},
           "handlers": handlers},
          open(f"{WORK}/out/surface.json", "w"))

print("methods:", sum(m["kind"] != "clinit" for m in J["methods"]), "reachable:", len(meth))
print("entry points:", {k: len(v) for k, v in entries.items()})
for k, v in units.items():
    print(f"  {k:28} {v['total']:5}  missing by name {len(v['missing']):4}  {v['missing'][:6]}")
print("reachable methods naming something Go names nowhere:", sum(bool(v["missing_evidence"]) for v in meth.values()))
