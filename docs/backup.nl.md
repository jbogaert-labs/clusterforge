# Back-up en terugzetten

## Wat bewaren

| Wat | Waar | Waarom |
| --- | --- | --- |
| Database | de dienst `postgres` | alles: clusters, nodes, instellingen, geschiedenis |
| `.env` | `/opt/clusterforge/.env` | **`CF_MASTER_KEY`** en het databasewachtwoord |
| Metrics (optioneel) | volume `vmdata` | geschiedenis van grafieken; groeit vanzelf terug |

ClusterForge maakt elke nacht een dump in `/opt/clusterforge/backups` (`clusterforge-<datum>-nightly.dump`) en houdt de laatste zeven. Met `CF_BACKUP_KEEP` in `.env` wijzig je dat aantal (`0` zet het uit), met `CF_BACKUP_DIR` de map. Deze dumps staan op dezelfde schijf als de database en bevatten `.env` niet: kopieer allebei naar een andere machine.

Elke update maakt vooraf ook een dump van de database. Een update vanuit de webinterface zet die in `/root/cf-backup`, samen met een kopie van `.env` en het compose-bestand; de installatieregel opnieuw uitvoeren zet hem in `/opt/clusterforge/backups` (`clusterforge-<datum>-<tijd>-before-update.dump`). Allebei houden ze de laatste vijf.

## Met de hand

```sh
cd /opt/clusterforge
mkdir -p /root/cf-backup
docker compose exec -T postgres pg_dump -U clusterforge -Fc clusterforge > /root/cf-backup/cf-$(date +%F).dump
cp .env /root/cf-backup/env-$(date +%F)
```

Kopieer `/root/cf-backup` naar een andere machine. Behandel het als geheim: de hoofdsleutel staat erin.

## Terugzetten

Dit vervangt de hele database. De database wordt eerst leeggemaakt: terugzetten over een nieuwere laat de nieuwere tabellen staan, en dan start de server niet.

```sh
cd /opt/clusterforge
cp /root/cf-backup/env-<datum> .env
docker compose up -d postgres
docker compose stop server backup
docker compose exec -T postgres psql -U clusterforge -d postgres -c 'DROP DATABASE IF EXISTS clusterforge WITH (FORCE)' -c 'CREATE DATABASE clusterforge OWNER clusterforge'
docker compose exec -T postgres pg_restore -U clusterforge -d clusterforge --no-owner --exit-on-error --single-transaction < /root/cf-backup/cf-<datum>.dump
docker compose up -d
```

Geeft `pg_restore` een fout, dan is er niets teruggezet: start de server niet en voer de laatste drie commando's opnieuw uit met een andere dump.

Zet terug op dezelfde versie die de dump maakte (of nieuwer: de server migreert bij de start). De hoofdsleutel in `.env` moet die van het moment van de dump zijn, anders zijn de bewaarde geheimen niet te lezen. Agents verbinden vanzelf opnieuw.

## ClusterForge als eigen cluster

Draait ClusterForge als eigen cluster van drie nodes ([HA](ha.md#clusterforge-zelf-in-ha)), dan zijn dit de back-ups:

| Wat | Waar |
| --- | --- |
| Nachtelijke dumps | `/var/backups/clusterforge-db/clusterforge/*.pgsql.zst` op de datanodes (Databases toont welke node) |
| Dumps van vóór een update | `/var/backups/cf-clusterforge/*.dump` op de node die het VIP had |
| Hoofdsleutel | `/etc/cf-clusterforge/master.key`, op elke node |

De dumps blijven op de nodes en gaan mee in de Proxmox-back-up van de node. Bewaar een kopie van de hoofdsleutel buiten het cluster.

### Terug naar een eerdere dump

Het cluster werkt, maar de gegevens moeten terug. Op de node met het VIP, als root (kopieer de dump er eerst naartoe als hij op een andere node staat):

```sh
/usr/local/lib/clusterforge/clusterforge-ctl.sh terugzetten /var/backups/cf-clusterforge/<dump>
```

Dat maakt eerst een dump van de huidige database, stopt de server, zet terug in één transactie en start de server weer. Is de dump niet te lezen, dan blijft de database zoals ze was. Voor een dump `.pgsql.zst` is `zstd` nodig op de node (`apt-get install zstd`).

### Het hele cluster is weg

Met Proxmox-back-ups van de nodes: zet ze alle drie terug van dezelfde nacht en start ze samen. Patroni kiest zelf de primary.

Zonder, met een dump en de hoofdsleutel:

1. [Installeer](install.md) ClusterForge op één machine, met de versie die de dump maakte (`CF_VERSION`) of nieuwer.
2. Zet de inhoud van `master.key` in `.env` als `CF_MASTER_KEY`.
3. Zet de dump terug zoals onder [Terugzetten](#terugzetten). Voor een dump `.pgsql.zst` is de regel voor het terugzetten:

    ```sh
    zstd -dc <dump>.pgsql.zst | docker compose exec -T postgres psql -U clusterforge -d clusterforge -v ON_ERROR_STOP=1 --single-transaction
    ```

4. Instellingen → Adres voor agents: vul het adres van deze machine in en laat de agents ernaar wijzen.
5. Rol een nieuw cluster uit en [verhuis](ha.md#clusterforge-zelf-in-ha) ernaartoe.

Oefen dit één keer voor je het nodig hebt, op een machine die de agents niet kunnen bereiken.

## Je clusters

ClusterForge controleert ook de back-ups van de clusters die het beheert: Back-ups → Controle zet ze terug in een sandbox-VM, en de plugin config-back-up houdt versies bij van `/etc` op elke node en van OPNsense.
