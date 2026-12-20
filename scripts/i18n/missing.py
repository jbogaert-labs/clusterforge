#!/usr/bin/env python3
"""Lists the Dutch Go texts that are not in the catalog yet.

  go run ./scripts/i18n/goextract internal > /tmp/nl.jsonl
  go run ./scripts/i18n/goextract cmd >> /tmp/nl.jsonl
  python3 scripts/i18n/missing.py /tmp/nl.jsonl

Each line: file:line<TAB>text. Translate them in
internal/locale/catalog/en.json (key = the Dutch text with %s/%d as in the
code, value = English; reorder arguments with %[2]s).
"""
import json, os, sys

here = os.path.dirname(os.path.abspath(__file__))
cat = json.load(open(os.path.join(here, "..", "..", "internal", "locale", "catalog", "en.json"), encoding="utf-8"))
for line in open(sys.argv[1], encoding="utf-8"):
    line = line.strip()
    if not line:
        continue
    for o in (json.loads(line) if line.startswith("[") else [json.loads(line)]):
        # A Sprintf with a concatenated format is sometimes in the catalog
        # with %% (older extraction); that counts too.
        if o["p"] not in cat and o["p"].replace("%", "%%") not in cat:
            print(f'{o["f"]}:{o["l"]}\t{o["p"]!r}')
