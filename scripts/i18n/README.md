# Vertalingen van de Go-kant (EN/NL)

De server schrijft zijn teksten in het Nederlands. `internal/locale/catalog/en.json`
vertaalt ze naar het Engels op de rand:

- **API**: de middleware `localize` (internal/httpapi/localize.go) vertaalt elke
  JSON-tekst met een spatie in het antwoord als de browser `X-CF-Locale: en`
  (of `?lang=en`) meestuurt. De webapp doet dat vanzelf.
- **Meldingen en e-mails** (ntfy, mail, meldcentrum): `notify.Localize` in de
  standaardtaal van de installatie (`locale.Server()`).

Een sleutel is de Nederlandse tekst zoals in de code, met `%s`, `%d`, `%v`, `%q`
of `%w` voor wat erin komt (`%%` voor een letterlijk procentteken). De Engelse
waarde heeft dezelfde verbs; de volgorde omwisselen kan met `%[2]s`. Wat in een
`%s` komt, wordt zelf ook vertaald, en foutketens (`a: b`) per deel.

Nieuwe teksten vinden:

```sh
(go run ./scripts/i18n/goextract internal; go run ./scripts/i18n/goextract cmd) > /tmp/nl.jsonl
python3 scripts/i18n/missing.py /tmp/nl.jsonl
```

Bewust niet vertaald: shellscripts, SQL, configbestanden, prompts voor de
AI, uitvoer van commando's en korte losse woorden (die zouden te breed matchen).
`go test ./internal/locale` controleert de catalogus.
