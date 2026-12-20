# Backlog

Work list for ClusterForge, top to bottom. Each item is its own pull request
with green CI; a finished item gets its PR number and moves to "Done". New
features ship as a plugin (on/off, nothing in the core when off).

Priority: **H** high, **M** medium, **L** low.

Week of 21 December: no new features, only improving existing code, bugs,
security and thorough testing.

## Open

| # | Item | Kind | Prio | Why |
|---|---|---|---|---|
| 371 | Fast real health check (write test, 1-2 s, fall 3) for the other HA templates too (authentik, npm, homepage, vaultx, cssthema, rustdesk, media-platform, home-assistant, postfix) | ha | H | ClusterForge itself has it; a stuck host gave slow failover on the other clusters. Review the check and timeouts per template. |
| 372 | Lower the leak-scan baseline: private addresses and real domains out of code, tests and examples, then `scripts/lekscan.sh --update` | security | H | The repository is public; the baseline may only go down. |
| 373 | OpenAPI spec (api/openapi.yaml) descriptions in English | docs | M | Everything public is English; the spec is still Dutch (about 2,500 lines). |
| 374 | Go module path from github.com/Jonasz1996/clusterforge to github.com/jbogaert-labs/clusterforge | chore | M | The old repository is private now; `go install` and pkg.go.dev point to it. |
| 375 | Code comments in English, package by package, when touching a file | docs | L | Public source; do it gradually so reviews stay small. |
| 364 | Button: undo the automatic MariaDB upgrade (with confirmation) | gui | L | The drop-in must be reversible. |
| 365 | Runbook: stuck-MariaDB alarm, what to do yourself | docs | M | For when ClusterForge no longer steps in. |
| 366 | Test with real Galera: kill with wsrep_on=OFF on a Joined node | test | M | The fake agent does not prove that MariaDB really allows it. |
| 367 | API guide: metrics, tables and alarms of the stuck-MariaDB self-healing | docs | L | Close every round. |

## Done

| # | Item | PR |
|---|---|---|
| — | Leak scan in CI (gitleaks + internal paths/addresses), Dependabot, backlog in this repository | #18 |
