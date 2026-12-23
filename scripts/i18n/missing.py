#!/usr/bin/env python3
"""Lists the Dutch Go texts that are not in the catalog yet.

  go run ./scripts/i18n/goextract internal > /tmp/nl.jsonl
  go run ./scripts/i18n/goextract cmd >> /tmp/nl.jsonl
  python3 scripts/i18n/missing.py /tmp/nl.jsonl [--max N]

Each line: file:line<TAB>text. Translate them in
internal/locale/catalog/en.json (key = the Dutch text with %s/%d as in the
code, value = English; reorder arguments with %[2]s).
"""
import argparse, json, os, sys

here = os.path.dirname(os.path.abspath(__file__))
cat = json.load(open(os.path.join(here, "..", "..", "internal", "locale", "catalog", "en.json"), encoding="utf-8"))
ap = argparse.ArgumentParser()
ap.add_argument("extract", help="output of goextract (JSON lines)")
ap.add_argument("--max", type=int, default=-1,
                help="fail (exit 1) when more texts than this are missing; for CI")
args = ap.parse_args()
missing = 0
for line in open(args.extract, encoding="utf-8"):
    line = line.strip()
    if not line:
        continue
    for o in (json.loads(line) if line.startswith("[") else [json.loads(line)]):
        # A format can be in the catalog with %% where the code has % (an
        # older extraction) or the other way round; both count.
        p = o["p"]
        if p not in cat and p.replace("%", "%%") not in cat and p.replace("%%", "%") not in cat:
            missing += 1
            print(f'{o["f"]}:{o["l"]}\t{p!r}')
if args.max >= 0:
    print(f"{missing} texts missing (at most {args.max} allowed)", file=sys.stderr)
    if missing > args.max:
        print("translate the new texts in internal/locale/catalog/en.json", file=sys.stderr)
        sys.exit(1)
