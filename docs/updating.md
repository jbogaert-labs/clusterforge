# Updating

ClusterForge uses [semantic versioning](https://semver.org/): a **patch** (1.2.**3**) only fixes things, a **minor** (1.**3**.0) adds features with automatic database migrations, a **major** (**2**.0.0) needs manual steps that the release notes describe. Read the [changelog](https://github.com/jbogaert-labs/clusterforge/blob/main/CHANGELOG.md) first.

## From the web interface (recommended)

Settings → About & updates shows the running version, checks for new releases (once you set a release URL, such as `https://github.com/jbogaert-labs/clusterforge`) and shows their notes. **Update to vX.Y.Z** then:

1. dumps the database and copies `.env` and the compose file to `/root/cf-backup`,
2. pulls the new image and the compose file of that version,
3. checks the signature of a release image: it must be signed by the release workflow of its GitHub repository for exactly the pulled digest, otherwise nothing changes; the digest is recorded in `image-digests` next to `compose.yaml`,
4. restarts the stack and waits for the health check with the new version,
5. rolls everything back — including the database when migrations ran — if the new version is not healthy.

This needs the ClusterForge agent on the machine that runs the server (Nodes → Install agent, on that machine itself). Without it, use the command line.

## From the command line

Run the install line again. It keeps your `.env`, backs up the database to `backups/`, downloads the current `compose.yaml`, pulls the new images and restarts:

```sh
curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | bash
```

On Windows: `irm https://docs.jbogaert.be/clusterforge/install.ps1 | iex`.

This follows `latest`. If `CF_IMAGE` in `.env` names a fixed version (the web interface sets one when it updates), the installer leaves it alone and says so. To move to one specific version with the automatic rollback of the web interface, use the update script that ships in that image:

```sh
cd /opt/clusterforge
IMAGE=ghcr.io/jbogaert-labs/clusterforge-server:v0.22.0
sudo docker run --rm --entrypoint /usr/local/bin/clusterforge-server "$IMAGE" update-script "$IMAGE" > update.sh
sudo sh update.sh
```

## ClusterForge as its own cluster

When ClusterForge runs as its own HA cluster (template `clusterforge`), it is **managed by ClusterForge**: About & updates shows no update button but the exact steps. Update from Settings → ClusterForge itself: fill in the tag, press **Check**, confirm with your code and press **Update**. The other nodes fetch the image first, then the VIP node updates.

## Agents

After a server update, agents update themselves (Nodes → Update agents; production nodes only with the "Also production" checkbox).

Older agents are refused with "update agent"; see [Agents](agents.md#compatibility-between-agent-and-server).
