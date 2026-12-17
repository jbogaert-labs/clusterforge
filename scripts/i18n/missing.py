#!/usr/bin/env python3
"""Toont de Nederlandse Go-teksten die nog niet in de catalogus staan.

  go run ./scripts/i18n/goextract internal > /tmp/nl.jsonl
  go run ./scripts/i18n/goextract cmd >> /tmp/nl.jsonl
  python3 scripts/i18n/missing.py /tmp/nl.jsonl

Elke regel: bestand:regel<TAB>tekst. Vertaal ze in
internal/locale/catalog/en.json (sleutel = de Nederlandse tekst met %s/%d
zoals in de code, waarde = Engels; volgorde omwisselen kan met %[2]s).
"""
import json, os, sys

here = os.path.dirname(os.path.abspath(__file__))
cat = json.load(open(os.path.join(here, "..", "..", "internal", "locale", "catalog", "en.json"), encoding="utf-8"))
for line in open(sys.argv[1], encoding="utf-8"):
    line = line.strip()
    if not line:
        continue
    for o in (json.loads(line) if line.startswith("[") else [json.loads(line)]):
        # Een Sprintf met een samengevoegd formaat staat soms met %% in de
        # catalogus (oudere extractie); die telt ook.
        if o["p"] not in cat and o["p"].replace("%", "%%") not in cat:
            print(f'{o["f"]}:{o["l"]}\t{o["p"]!r}')
