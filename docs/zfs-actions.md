# ZFS actions API

ClusterForge can run a fixed list of ZFS actions on the Proxmox hosts for another program. The first client is the disk management of [media](https://github.com/jbogaert-labs/media) (Admin → Disk management). That program runs in an unprivileged container and cannot reach a host itself. The plugin **ZFS** must be on.

The Proxmox API already covers creating a pool, adding it as storage, and container mount points. This API covers what the Proxmox API lacks: scrubs, snapshots, growing a pool, log, cache and special devices, datasets, and the ARC limit.

## Token

Create an API token under **Settings → API tokens** with the purpose **ZFS actions**. This sets the scope `zfs`, and the token applies to all clusters. It is refused on every other route, and no other token (unscoped, dashboard, pentest, metrics, AI) can use these routes. Send it as `Authorization: Bearer cfa_…`.

## Routes

| Method | Path | Returns |
| --- | --- | --- |
| GET | `/api/v1/zfs/hosts` | `hosts` (`node` = the Proxmox node name, `online`, `problem` when the agent cannot run anything) and `actions` |
| GET | `/api/v1/zfs/hosts/{node}` | the ZFS state of the host: `pools` (sizes, health, layout, autoexpand/autotrim, scrubbing, `devices` with class `data`/`log`/`cache`/`spare`/`special`/`dedup`), `datasets` (with compression, recordsize, atime, sync, quota, reservation), `snapshots` (oldest first, at most 5000), `arc` (`max`, `configured`, `size`, `c_max`, hits, misses), `mem_total` |
| POST | `/api/v1/zfs/hosts/{node}/actions` | body `{action, params, dry_run}`: the `plan` (`command`, `warnings`, `devices`, `undoable`) and, after a run, the last 200 lines of `output` |

Every action is checked against a fresh state of the host. With `dry_run: true` it is only checked and nothing runs. One action runs per host at a time, and every run (also a failed one) is written to the event log as `zfs.action_done` or `zfs.action_failed`, with the command and the token name.

## Actions

| Action | Params | Command |
| --- | --- | --- |
| `scrub_start` / `scrub_stop` | `pool` | `zpool scrub [-s] <pool>` |
| `snapshot_create` | `dataset`, `name`, `recursive` | `zfs snapshot [-r] <dataset>@<name>` |
| `snapshot_destroy` | `snapshot` | `zfs destroy <dataset>@<name>` (only a snapshot that exists) |
| `pool_add` | `pool`, `layout` (`mirror`, `raidz`, `raidz2`, `raidz3` or empty for one disk), `devices` | `zpool add <pool> <layout> <disks>` |
| `pool_attach` | `pool`, `device` (a member), `new_device` | `zpool attach`: turn a single disk into a mirror, or make a mirror wider |
| `pool_replace` | `pool`, `device`, `new_device` | `zpool replace` |
| `pool_expand` | `pool`, `device` | `zpool online -e` (use the space of a larger disk) |
| `pool_add_log` | `pool`, `devices` (1, or 2 for a mirror) | `zpool add <pool> log [mirror] …` |
| `pool_add_cache` | `pool`, `devices` | `zpool add <pool> cache …` |
| `pool_add_special` | `pool`, `devices` (at least 2) | `zpool add <pool> special mirror …` |
| `pool_remove` | `pool`, `device` | `zpool remove`: only a log, cache or spare device |
| `pool_set` | `pool`, `prop` (`autoexpand`, `autotrim`), `value` (`on`, `off`) | `zpool set` |
| `dataset_create` | `dataset` (below an existing one), `props` | `zfs create -o …` |
| `dataset_set` | `dataset`, `props` | `zfs set …` |
| `arc_max` | `bytes` (0 = the ZFS default, otherwise 1 GiB to 90 % of the memory) | `zfs_arc_max`, live and in `/etc/modprobe.d/zfs.conf` |

Dataset properties on the list: `compression`, `recordsize`, `atime`, `relatime`, `sync`, `xattr`, `acltype`, `snapdir`, `canmount`, `quota`, `refquota`, `reservation`, `refreservation`, `mountpoint`, and `casesensitivity` (only at creation). Each has a fixed set or pattern of values.

### Safety

- There is no free shell. Each action is a template, and its parameters must match strict patterns, so no value needs shell quoting.
- Nothing passes `-f`. That means `zpool` and `zfs` still refuse a disk that is in use, or a vdev with a different redundancy than the pool.
- A disk that joins a pool must be a whole disk (a partition is allowed only for log and cache), it must not be in a pool, and on the host it must have no file system and no mount. This is checked again right before the command runs.
- Destroying a pool or a dataset, rolling back, and exporting or importing are not on the list.
- Members of a pool (for attach, replace, expand and remove) are read with `zpool status -j`, which needs OpenZFS 2.3 or newer (Proxmox VE 9).

### Warnings

A plan carries warning codes that a client shows before running:

- `add_permanent`: a data vdev cannot be removed again from a raidz pool.
- `no_redundancy`: a single disk without redundancy.
- `layout_differs`: a layout other than the pool's own.
- `resilver`: the pool resilvers, which takes hours on large disks.
- `replace_healthy`: the disk being replaced is still online.
- `log_single`: a single log device.
- `special_permanent`: the special vdev holds metadata, and the pool depends on it.
- `snapshot_gone`: a destroyed snapshot cannot come back.
- `sync_disabled`: `sync=disabled` can lose the last seconds of writes on a power cut.
- `recordsize_new_files`: a new recordsize applies to new files only.
- `mountpoint_moves`: the dataset moves.
- `arc_large`: the ARC limit is above half of the memory.

## Errors

The error is JSON `{error, message}`. The `error` codes are:

| HTTP | `error` | Meaning |
| --- | --- | --- |
| 422 | `zfs_<code>` | the request does not pass the checks (for example `zfs_device_in_pool` or `zfs_layout_disks`) |
| 404 | `zfs_no_host` | no Proxmox host with an agent by that node name |
| 409 | `zfs_host` | the agent cannot run anything now |
| 502 | `zfs_failed` | the command failed on the host; `output` holds its last lines |
