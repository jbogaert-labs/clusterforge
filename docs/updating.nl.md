# Bijwerken

ClusterForge volgt [semantic versioning](https://semver.org/lang/nl/): een **patch** (1.2.**3**) herstelt alleen, een **minor** (1.**3**.0) voegt functies toe met automatische databasemigraties, een **major** (**2**.0.0) vraagt handwerk dat de release-notes beschrijven. Lees eerst de [wijzigingen](https://github.com/jbogaert-labs/clusterforge/blob/main/CHANGELOG.md).

## Vanuit de webinterface (aangeraden)

Instellingen → Over & updates toont de versie die draait, kijkt naar nieuwe releases (zodra je een release-URL instelt, zoals `https://github.com/jbogaert-labs/clusterforge`) en toont hun notes. **Bijwerken naar vX.Y.Z** doet dan:

1. een dump van de database en een kopie van `.env` en het compose-bestand in `/root/cf-backup`,
2. het nieuwe image en het compose-bestand van die versie ophalen,
3. de handtekening van een release-image nakijken: het moet ondertekend zijn door de release-workflow van zijn GitHub-repository, voor precies de gehaalde digest, anders verandert er niets; de digest komt in `image-digests` naast `compose.yaml`,
4. de stack herstarten en wachten op de gezondheidscontrole met de nieuwe versie,
5. alles terugdraaien, ook de database als er migraties liepen, als de nieuwe versie niet gezond wordt.

Dat vraagt de ClusterForge-agent op de machine waar de server draait (Nodes → Agent installeren, op die machine zelf). Zonder: gebruik de commandoregel.

## Op de commandoregel

Voer de installatieregel opnieuw uit. Die houdt je `.env`, maakt een back-up van de database in `backups/`, haalt de huidige `compose.yaml` en de nieuwe images, en herstart:

```sh
curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | bash
```

Op Windows: `irm https://docs.jbogaert.be/clusterforge/install.ps1 | iex`.

Dat volgt `latest`. Staat in `.env` een vaste versie in `CF_IMAGE` (de webinterface zet die bij bijwerken), dan laat het script die staan en zegt het dat. Naar één bepaalde versie, met het automatisch terugdraaien van de webinterface, gaat met het updatescript uit dat image:

```sh
cd /opt/clusterforge
IMAGE=ghcr.io/jbogaert-labs/clusterforge-server:v0.22.0
sudo docker run --rm --entrypoint /usr/local/bin/clusterforge-server "$IMAGE" update-script "$IMAGE" > update.sh
sudo sh update.sh
```

## ClusterForge als eigen cluster

Draait ClusterForge als eigen HA-cluster (template `clusterforge`), dan is het **beheerd door ClusterForge**: Over & updates toont geen knop maar de exacte stappen. Werk bij via Instellingen → ClusterForge zelf: vul de tag in, druk **Controleren**, bevestig met je code en druk **Bijwerken**. Eerst halen de andere nodes het image, daarna werkt de VIP-node bij.

## Agents

Na een serverupdate werken de agents zichzelf bij (Nodes → Agents bijwerken; productienodes alleen met het vinkje "Ook productie").

Oudere agents worden geweigerd met "update agent"; zie [Agents](agents.md#compatibiliteit-agent-en-server).
