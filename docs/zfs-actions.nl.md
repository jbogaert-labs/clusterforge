# ZFS-handelingen (API)

ClusterForge kan voor een ander programma een vaste lijst ZFS-handelingen uitvoeren op de Proxmox-hosts. De eerste gebruiker is het schijfbeheer van [HomeCloud-X](https://github.com/jbogaert-labs/homecloud-x) (Beheer → Schijfbeheer). Dat programma draait in een onbevoorrechte container en kan zelf niet aan een host. De plugin **ZFS** moet aan staan.

Wat de Proxmox-API al kan, blijft daar: een pool maken, opslag toevoegen en mount points van containers. Deze API doet wat de Proxmox-API niet kan: scrubs, snapshots, een pool uitbreiden, log-, cache- en special-apparaten, datasets en de ARC-limiet.

## Token

Maak onder **Instellingen → API-tokens** een token met als doel **ZFS-handelingen**. Dat geeft het de scope `zfs`, en het token geldt voor alle clusters. Het wordt op elke andere route geweigerd, en geen ander token kan deze routes gebruiken.

## Routes en handelingen

Zie de [Engelse pagina](zfs-actions.md) voor de volledige tabel. Kort samengevat:

- `GET /api/v1/zfs/hosts`: de Proxmox-hosts met een agent.
- `GET /api/v1/zfs/hosts/{node}`: de pools, apparaten, datasets, snapshots en ARC van een host.
- `POST /api/v1/zfs/hosts/{node}/actions` met `{action, params, dry_run}`: één handeling uit de lijst. Met `dry_run` wordt ze alleen gecontroleerd en loopt er niets.

Er is geen vrije shell, en niets gebruikt `-f`. Een nieuwe schijf moet een lege, volledige schijf zijn, en dat controleert de host vlak voor het commando nog eens. Een pool of dataset verwijderen staat niet op de lijst.

`pool_import` importeert alleen een pool die netjes geëxporteerd is (nooit `-f`) en voert geen `zpool upgrade` uit. `ct_bind_mount` koppelt alleen het mountpoint van een ZFS-bestandssysteem in een container (`pct set <vmid> -mpN …`), nooit de root van de host, de schijf van een gast of een systeemmap van de container.

## Overstappen van TrueNAS

1. Exporteer de pool in TrueNAS (Storage → Export/Disconnect, zonder gegevens te wissen) en zet de schijven in de Proxmox-host.
2. `GET /zfs/hosts/{node}` toont de pool onder `importable`. Voer `pool_import` uit (met `new_name` als de naam al bestaat).
3. Voer `ct_bind_mount` uit met `read_only: true` om een dataset in de container te tonen, bijvoorbeeld onder de importmap van HomeCloud-X, en importeer de bestanden van daar. Elke handeling komt in het logboek, ook een mislukte.
