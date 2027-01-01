#!/usr/bin/env python3
"""Script methods Go declares only as stubs that panic: names in a NotPorted list that no
map of internal/script implements. Run from the repository root; SCRIPTS is argv[1].
A lower bound: a name one object implements and another stubs is not listed."""
import glob, re, sys
stub=set(); real=set()
for f in glob.glob("internal/**/*.go",recursive=True):
    if f.endswith("_test.go"): continue
    s=open(f).read()
    for m in re.finditer(r'(?:NotPorted\s*=\s*\[\]string|notPorted\(\[\]string)\s*\{(.*?)\}',s,re.S):
        stub|=set(re.findall(r'"(\w+)"',m.group(1)))
    if f.startswith("internal/script"):
        real|=set(re.findall(r'"(\w+)":\s*\{',s))
        real|=set(re.findall(r'\["(\w+)"\]\s*=',s))
only=sorted(stub-real)
sc=sys.argv[1]
files={p:open(p,errors="replace").read() for p in glob.glob(sc+"/**/*.js",recursive=True)}
used=sorted(((n,sum(bool(re.search(r"\.%s\("%n,s)) for s in files.values())) for n in only),key=lambda x:-x[1])
used=[u for u in used if u[1]]
print(len(stub),len(only),len(used),used)
