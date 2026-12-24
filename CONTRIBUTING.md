# Contributing

Thanks for helping! A few rules keep ClusterForge maintainable.

## Before you start

- For anything larger than a small fix, open an issue first so we can agree on the approach.
- Every new feature outside the core is a **plugin** (`internal/plugins`): it can be switched off, and nothing of it runs when it is off.
- No hard-coded user-facing text in the web interface: add a key to `web/src/locales/en.json` **and** `nl.json` and use `t("key")`. `pnpm lint:locales` checks this.
- No hard-coded addresses, hostnames or secrets: make them configuration.

## Development

```sh
make dev-up          # PostgreSQL and VictoriaMetrics in Docker
make test            # Go tests (needs CF_TEST_DATABASE_URL)
scripts/test-db.sh   # only the tests with a database, each package with its own
cd web && pnpm install && pnpm dev
```

Before you open a pull request:

```sh
make generate        # sqlc, OpenAPI server and TypeScript types
go test ./...
cd web && pnpm lint && pnpm lint:locales && pnpm typecheck && pnpm test && pnpm build
```

Add a line under **Unreleased** in [CHANGELOG.md](CHANGELOG.md).

## Pull requests

- Keep a pull request to one topic, with a short test list in the description.
- CI must be green. The `lekscan` job runs gitleaks and `scripts/lekscan.sh`: no secrets, and no private addresses or real domains in code, tests or examples. Use `10.42.x.x`, `192.0.2.x` or `example.com`, or make it a parameter.
- Database changes are new migrations in `migrations/` (never edit a released one) and must have a `-- +goose Down`.

## License

By contributing you agree that your contribution is licensed under the [GNU Affero General Public License v3.0](LICENSE), the same license as ClusterForge.
