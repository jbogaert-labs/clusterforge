# ZFS actions API

ClusterForge can run a fixed list of ZFS actions on the Proxmox hosts for another program. The first client is the disk management of [HomeCloud-X](https://github.com/jbogaert-labs/homecloud-x) (Admin → Disk management). That program runs in an unprivileged container and cannot reach a host itself. The plugin **ZFS** must be on.

The Proxmox API already covers creating a pool, adding it as storage, and container mount points. This API covers what the Proxmox API lacks: scrubs, snapshots, growing a pool, log, cache and special devices, datasets, and the ARC limit.

## Token

Create an API token under **Settings → API tokens** with the purpose **ZFS actions**. This sets the scope `zfs`, and the token applies to all clusters. It is refused on every other route, and no other token (unscoped, dashboard, pentest, metrics, AI) can use these routes. Send it as `Authorization: Bearer cfa_…`.

## Routes

| Method | Path | Returns |
| --- | --- | --- |
| GET | `/api/v1/zfs/hosts` | `hosts` (`node` = the Proxmox node name, `online`, `problem` when the agent cannot run anything) and `actions` |
| GET | `/api/v1/zfs/hosts/{node}` | the ZFS state of the host: `pools` (sizes, health, layout, autoexpand/autotrim, scrubbing, `devices` with class `data`/`log`/`cache`/`spare`/`special`/`dedup`), `datasets` (with compression, recordsize, atime, sync, quota, reservation), `snapshots` (oldest first, at most 5000), `arc` (`max`, `configured`, `size`, `c_max`, hits, misses), `mem_total`, `importable` (pools that `zpool import` finds: `name`, `id`, `state`, `other_system`) |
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
| `pool_import` | `pool`, `id` (needed when two pools have that name), `new_name` (optional) | `zpool import <id> [<new name>]`: only a pool that was exported cleanly |
| `ct_bind_mount` | `dataset`, `vmid`, `ct_path`, `read_only` | `pct set <vmid> -mpN <mountpoint>,mp=<ct_path>[,ro=1]` at the first free `mpN` |

Dataset properties on the list: `compression`, `recordsize`, `atime`, `relatime`, `sync`, `xattr`, `acltype`, `snapdir`, `canmount`, `quota`, `refquota`, `reservation`, `refreservation`, `mountpoint`, and `casesensitivity` (only at creation). Each has a fixed set or pattern of values.

### Safety

- There is no free shell. Each action is a template, and its parameters must match strict patterns, so no value needs shell quoting.
- Nothing passes `-f`. That means `zpool` and `zfs` still refuse a disk that is in use, or a vdev with a different redundancy than the pool.
- A disk that joins a pool must be a whole disk (a partition is allowed only for log and cache), it must not be in a pool, and on the host it must have no file system and no mount. This is checked again right before the command runs.
- Destroying a pool or a dataset, rolling back and exporting are not on the list.
- `pool_import` never forces: a pool that another system did not export (`other_system`) is refused, and so is a name that is already in use (give `new_name`). The pool is not upgraded, so it can still go back to the system it came from.
- `ct_bind_mount` binds the mountpoint of a ZFS file system only, never the root of the host or the disk of a guest (`subvol-*`, `vm-*`, `*/ROOT`), and never over a system directory of the container (`/etc`, `/usr`, `/proc`, ...). On the host it checks that the container is there, the dataset is mounted and neither path is bound yet.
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
- `import_mountpoints`: the datasets of an imported pool mount where the pool says (often `/<pool>`).
- `import_no_upgrade`: the pool keeps its feature flags; `zpool upgrade` is left to the admin.
- `pool_degraded`: the pool is imported without full redundancy.
- `bind_uid_map`: in an unprivileged container, files of host user N show up as user N − 100000, so files of TrueNAS users may only be readable when they are readable for everyone.
- `bind_writable`: the container can change and delete the files.
- `bind_restart`: a running container may only see the mount after a restart.

## Moving off TrueNAS

1. In TrueNAS, export the pool (Storage → Export/Disconnect, without destroying data) and move the disks to the Proxmox host.
2. `GET /zfs/hosts/{node}` lists it under `importable`. Run `pool_import` (with `new_name` if the name is taken).
3. Run `ct_bind_mount` with `read_only: true` to show a dataset inside the container, for example under the import folder of HomeCloud-X, and import the files from there.

## Errors

The error is JSON `{code, message}`. The codes are:

| HTTP | `code` | Meaning |
| --- | --- | --- |
| 422 | `zfs_<code>` | the request does not pass the checks (for example `zfs_device_in_pool` or `zfs_layout_disks`) |
| 404 | `zfs_no_host` | no Proxmox host with an agent by that node name |
| 409 | `zfs_host` | the agent cannot run anything now |
| 502 | `zfs_failed` | the command failed on the host; `output` holds its last lines |
