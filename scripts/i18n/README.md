# Translations on the Go side (EN/NL)

The server writes its texts in Dutch. `internal/locale/catalog/en.json`
translates them to English at the edge:

- **API**: the middleware `localize` (internal/httpapi/localize.go) translates
  every JSON text with a space in the response when the browser sends
  `X-CF-Locale: en` (or `?lang=en`). The web app does that by itself.
- **Notifications and e-mails** (ntfy, mail, notification centre):
  `notify.Localize` in the installation's default language (`locale.Server()`).

A key is the Dutch text as in the code, with `%s`, `%d`, `%v`, `%q` or `%w`
for what goes in (`%%` for a literal percent sign). The English value has the
same verbs; reorder them with `%[2]s`. What goes into a `%s` is translated as
well, and error chains (`a: b`) part by part.

Finding new texts:

```sh
(go run ./scripts/i18n/goextract internal; go run ./scripts/i18n/goextract cmd) > /tmp/nl.jsonl
python3 scripts/i18n/missing.py /tmp/nl.jsonl
```

Deliberately not translated: shell scripts, SQL, config files, prompts for the
AI, command output and short single words (they would match too widely).
`go test ./internal/locale` checks the catalog.
