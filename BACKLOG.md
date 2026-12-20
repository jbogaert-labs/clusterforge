# Backlog

Werklijst van ClusterForge. Sinds 20/12 is deze repo (jbogaert-labs/clusterforge)
de bron; de volledige geschiedenis van de backlog (rondes 1-29, punten 1-370)
staat in het archief Jonasz1996/ClusterForge.

Werkwijze: van boven naar onder, elk punt een eigen PR met groene CI. Een
afgewerkt punt krijgt het PR-nummer en gaat naar "Klaar". Nieuwe functies komen
als plugin (aan/uit, niets in de kern als ze uit staan).

Prioriteit: **H** hoog, **M** middel, **L** laag.

Week van 21/12: geen nieuwe functies. Alleen bestaande code verbeteren, bugs,
security en intensief testen.

## Open

| # | Punt | Soort | Prio | Waarom |
|---|---|---|---|---|
| 371 | Snelle echte check (health met schrijftest, 1-2 s, fall 3) ook voor de andere HA-templates (authentik, npm, homepage, vaultx, cssthema, rustdesk, media-platform, home-assistant, postfix) | ha | H | ClusterForge zelf heeft het al; een vastgelopen host gaf bij de andere clusters trage failover. Per template de bestaande check en timeouts nakijken. |
| 372 | Lekscan-baseline omlaag: interne adressen en eigen domeinen uit code, tests en voorbeelden (siteprofiel), daarna `scripts/lekscan.sh --update` | security | H | De repo is publiek; de baseline mag alleen dalen. |
| 364 | Knop: automatische mariadb-upgrade terugzetten (met bevestiging) | gui | L | De drop-in moet ongedaan te maken zijn. |
| 365 | Draaiboek: alarm vastgelopen MariaDB, wat je zelf doet | docs | M | Als ClusterForge niet meer ingrijpt. |
| 366 | Test met echte Galera: kill met wsrep_on=OFF op een Joined node | test | M | De fake-agent bewijst niet dat MariaDB het echt toelaat. |
| 367 | API-gids: metrieken, tabellen en alarmen van ronde 29 | docs | L | Elke ronde afsluiten. |

## Klaar

| # | Punt | PR |
|---|---|---|
| — | Lekscan in CI (gitleaks + interne paden/adressen), dependabot, backlog naar de org-repo | (deze) |
