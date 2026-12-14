# Back-up en terugzetten

## Wat bewaren

| Wat | Waar | Waarom |
| --- | --- | --- |
| Database | de dienst `postgres` | alles: clusters, nodes, instellingen, geschiedenis |
| `.env` | `/opt/clusterforge/.env` | **`CF_MASTER_KEY`** en het databasewachtwoord |
| Metrics (optioneel) | volume `vmdata` | geschiedenis van grafieken; groeit vanzelf terug |

Elke update (webinterface of `install.sh update`) maakt al een dump van de database en een kopie van `.env` en het compose-bestand in `/root/cf-backup`, en houdt de laatste vijf.

## Met de hand

```sh
cd /opt/clusterforge
mkdir -p /root/cf-backup
docker compose exec -T postgres pg_dump -U clusterforge -Fc clusterforge > /root/cf-backup/cf-$(date +%F).dump
cp .env /root/cf-backup/env-$(date +%F)
```

Kopieer `/root/cf-backup` naar een andere machine. Behandel het als geheim: de hoofdsleutel staat erin.

## Terugzetten

```sh
cd /opt/clusterforge
cp /root/cf-backup/env-<datum> .env
docker compose up -d postgres
docker compose stop server
docker compose exec -T postgres pg_restore -U clusterforge -d clusterforge --clean --if-exists < /root/cf-backup/cf-<datum>.dump
docker compose up -d
```

Zet terug op dezelfde versie die de dump maakte (of nieuwer: de server migreert bij de start). Agents verbinden vanzelf opnieuw.

## Je clusters

ClusterForge controleert ook de back-ups van de clusters die het beheert: Back-ups → Controle zet ze terug in een sandbox-VM, en de plugin config-back-up houdt versies bij van `/etc` op elke node en van OPNsense.
