# Disk space

A full disk stops services, can damage a database and pauses a VM that can no longer write. The shipped templates watch every place where space can run out, warn ahead when it fills at the current pace, and raise the highest severity when it really is about to be full. Monitoring only reports: it never deletes anything.

## What is watched

| Space | Template | Where the numbers come from |
| --- | --- | --- |
| Every file system on a disk of a node | *ClusterForge Linux-basis* (and every template built on it) | The ClusterForge agent |
| Every storage pool of a node: ZFS pools and LVM thin pools | *ClusterForge Linux-node* (and every template built on it) | The ClusterForge agent, from this version on |
| Every storage of a Proxmox node | *ClusterForge Proxmox VE* | The Proxmox inventory ClusterForge keeps; no agent needed |
| A VM that stands still | *ClusterForge Proxmox VE* | The same inventory, also for a VM without an agent |

## The four steps

Each file system, each storage pool and each storage gets the same rules. A rule depends on the worse ones, and the level on the pace, so a disk that fills up tells one story: a disk that jumps to full raises one alert, not four, and a level that is passed while a pace problem is open is in the problem list without an alert of its own. It is reported when the pace problem closes with the level still too high.

| Rule | Severity | When |
| --- | --- | --- |
| *bijna vol* (almost full) | High | Above 90% for 5 minutes (a storage: 15 minutes) |
| *loopt vol* (filling up) | High | The usage kept rising during the last six hours and reaches 100% within a day at that pace |
| *loopt snel vol* (filling up fast) | Disaster | The usage kept rising during the last half hour and reaches 100% within six hours at that pace |
| *is vol* (full) | Disaster | At 98% or more for 3 minutes (a storage: 5 minutes) |

File systems keep their warning at 80% (*raakt vol*) and the rules for inodes.

The two pace rules use `timeleft()` with the fit `"steady"` (see [Data analysis](monitoring-analysis.md)): only usage that rose during the whole period counts, so one large file, a backup that ends or a download is not a pace. Their alert shows the time left at this pace and the usage, for example `Last value: 2h 44m; 96.2 %`.

The alert of a storage pool also names what takes the space, so the first look is at the right place: `Last value: 2h 44m; 96.2 %; top: data/vm-101-disk-0 500 GiB, data/subvol-105-disk-0 210 GiB, backup 96.5 GiB; snapshots: 426 GiB (data/vm-101-disk-0 300 GiB 3× 83d, +2)`.

A pace problem closes when the usage no longer heads for full over a longer period (a pause in the writing does not close it), or as soon as the usage dropped a full percent below its peak, because somebody made room. It stays open while the disk is at its full mark: the disk did not stop filling, it has nowhere left to go.

After a restart of the server a pace rule waits until it has seen its whole period again. The level rules work at once.

## Storage pools

A pool is where the disks of guests live, and it fills up in ways `df` does not show: snapshots that hold on to old data, thin volumes that grow, metadata. The agent of the node reads its ZFS pools and its LVM thin pools; a pool is named as `zpool` names it (`rpool`) or as `vg/pool` (`pve/data`). In a container there are no pools: they belong to the host.

| What | ZFS pool | LVM thin pool |
| --- | --- | --- |
| Usage | Used and available space of the root dataset: what can still be written, after parity and reservations. `zpool list` counts raw disk space and shows another number. | The data of the pool in use |
| Metadata | Part of the pool | Counted apart: a thin pool with room for data stops when its metadata is full |
| State | `ONLINE`, `DEGRADED`, `FAULTED`, `SUSPENDED`, ... | Not reported |
| Snapshots | The space only snapshots still hold, per dataset, with the number of snapshots and the age of the oldest | The number of snapshots and the age of the oldest |

Next to the four steps a pool has these rules:

| Rule | Severity | When |
| --- | --- | --- |
| *metadata bijna vol* | High | The metadata of a thin pool is above 80% for 5 minutes |
| *metadata is vol* | Disaster | The metadata of a thin pool is at 95% or more for 3 minutes |
| *is gedegradeerd* | High | A ZFS pool lost a disk and runs without a spare |
| *is uitgevallen* | Disaster | A ZFS pool is `FAULTED`, `UNAVAIL`, `SUSPENDED`, `REMOVED` or `OFFLINE` |
| *snapshots houden veel ruimte vast* | Warning | More than 30% of a ZFS pool is only held by snapshots; the alert names the datasets |

The alert of the snapshots waits behind the four steps: when the pool is almost full, its own alert already names the snapshots.

A pool whose disks hang can leave `zpool`, `zfs` or `lvs` waiting forever. The agent gives each of those commands a few seconds and does not start one again while the previous call still waits, so a pool in trouble does not hold up the other checks of the node. A pool that is suspended still reports its state when it no longer says how full it is.

ClusterForge reads the names, sizes and dates of volumes and snapshots. It never removes a snapshot or a volume.

## The same space, one problem

Space is often visible in more than one place. The rules are set up so that one of them reports it:

- **A ZFS dataset on the node that holds the pool** does not get the rules *loopt vol*, *loopt snel vol* and *is vol*: that space belongs to the pool. Its level rules (*raakt vol*, *bijna vol*) only speak when the dataset is more than two points fuller than its pool, which takes a quota of its own, or when the agent does not report the pool. A ZFS dataset inside a container is the disk of that container, with its own quota, and gets all rules.
- **A network share** is not a file system of the node: the agent measures the disks of the node itself. A share that is a Proxmox storage is watched by the storage rules.
- **A storage that all Proxmox nodes share** has the same numbers on every node. Its rules are enabled on one node: the first one that is online.
- **A storage on a file system or a storage pool that the agent of the node reports itself** stays silent as long as that report is there; the rule of the file system or the pool alerts. When the agent falls silent, the storage rule takes over after ten minutes. A directory storage is only placed on a file system when that is sure. The agent names everything that is mounted on the node, so a directory on a share that was mounted by hand, on a disk with a file system the agent does not measure or on a second mount of a disk keeps its own rules. With an agent from before this version only a storage that is a mount point itself is placed; the others alert next to their file system until the agent is updated.
- **LVM without a thin pool** counts allocated space, which is not a full disk: such a storage only keeps *bijna vol*, as an average problem.

## A VM that stands still

When a storage is full, QEMU stops a VM that cannot write to its disk: the VM stays "running" in most lists but does nothing. The template *ClusterForge Proxmox VE* counts the guests of the node in that state:

| Rule | Severity | When |
| --- | --- | --- |
| *Gast staat stil met een fout* | High | A guest has been in the state `io-error` or `internal-error` for 2 minutes |
| *Gast staat op pauze* | Warning | A guest has been `paused` for 15 minutes |

The alert names the guests (`101 (win11): io-error`). After making room, resume the VM in Proxmox.

## A file system that became read-only

After an error on a disk the kernel mounts the file system read-only to protect it. Nothing stops at once: services fail later, when they try to write. The agent reports with every file system how it is mounted, and the template *ClusterForge Linux-basis* raises *alleen-lezen geworden* (became read-only, high) for a file system that was writable and no longer is.

- A file system that has been read-only for as long as ClusterForge measures it gives no problem: a mount that was made that way, a read-only ZFS dataset, a snapshot.
- The problem stays until the file system can be written again or is no longer mounted. It does not close by itself while the file system is read-only.
- Whether the file system was writable before is read from its measurements of the last 24 hours, not from what the server remembers. A fault during an update or a failover of ClusterForge is reported all the same.
- Mounting a file system read-only on purpose raises the same problem. Close it by hand, or set `{$VFS.FS.READONLY.CONTROL:"/data"}` to `0` for that mount point.

Two faults do not show this way. An XFS file system that shut down after an error stays mounted as writable and answers every write with an error. A ZFS pool that is suspended does not change its mounts; the state of the pool reports that one (see [Storage pools](#storage-pools)).

## Thresholds

All thresholds are macros of the template. Change one for a single disk with a macro context on the host or the template, such as `{$VFS.FS.PUSED.MAX.FULL:"/mnt/media"}` = `99.5`.

| Macro | Default | Meaning |
| --- | --- | --- |
| `{$VFS.FS.PUSED.MAX.WARN}` | 80 | File system: warning |
| `{$VFS.FS.PUSED.MAX.CRIT}` | 90 | File system: almost full |
| `{$VFS.FS.PUSED.MAX.FULL}` | 98 | File system: full |
| `{$VFS.FS.FULL.TIME.CRIT}` | 6h | File system: term of *loopt snel vol*; `0` turns the rule off |
| `{$VFS.FS.FULL.TIME.WARN}` | 1d | File system: term of *loopt vol*; `0` turns the rule off |
| `{$VFS.FS.READONLY.CONTROL}` | 1 | File system: `0` turns *alleen-lezen geworden* off |
| `{$POOL.PUSED.MAX}` | 90 | Storage pool: almost full |
| `{$POOL.PUSED.MAX.FULL}` | 98 | Storage pool: full |
| `{$POOL.FULL.TIME.CRIT}` | 6h | Storage pool: term of *loopt snel vol*; `0` turns the rule off |
| `{$POOL.FULL.TIME.WARN}` | 1d | Storage pool: term of *loopt vol*; `0` turns the rule off |
| `{$POOL.META.PUSED.MAX}` | 80 | Thin pool: metadata almost full |
| `{$POOL.META.PUSED.MAX.FULL}` | 95 | Thin pool: metadata full |
| `{$POOL.SNAPSHOTS.PUSED.MAX}` | 30 | ZFS pool: share that only snapshots hold |
| `{$PVE.STORAGE.PUSED.MAX}` | 90 | Storage: almost full |
| `{$PVE.STORAGE.PUSED.MAX.FULL}` | 98 | Storage: full |
| `{$PVE.STORAGE.FULL.TIME.CRIT}` | 6h | Storage: term of *loopt snel vol*; `0` turns the rule off |
| `{$PVE.STORAGE.FULL.TIME.WARN}` | 1d | Storage: term of *loopt vol*; `0` turns the rule off |

The context of a file system is its mount point, that of a storage pool and of a storage its name: `{$POOL.PUSED.MAX:"rpool"}`.

## Items

| Key | Value |
| --- | --- |
| `vfs.fs.size[<mount>,pused]` | Usage of a file system in percent, as `df` shows it |
| `cf.fs.readonly[<mount>]` | How a file system is mounted: 0 writable, 1 read-only, 2 read-only while it still was writable in the last 24 hours |
| `cf.pool.discovery` | The storage pools of the node: `{#POOL}` and `{#POOLTYPE}` (`zfs` or `lvmthin`) |
| `cf.pool[<pool>,pused]` | Usage of a storage pool in percent |
| `cf.pool[<pool>,size]`, `cf.pool[<pool>,free]` | Its size and its free space in bytes |
| `cf.pool[<pool>,meta]` | Metadata of a thin pool in use, in percent |
| `cf.pool[<pool>,health]` | State of a ZFS pool |
| `cf.pool[<pool>,snapshots]` | Space of a ZFS pool that only snapshots hold, in bytes |
| `cf.pool[<pool>,detail]` | The three largest volumes and what the snapshots hold |
| `pve.storage.pused[<node>,<storage>]` | Usage of a Proxmox storage in percent |
| `pve.guests.count[<state>,...]` | Number of guests of the Proxmox node in one of these states |
| `pve.guests.list[<state>,...]` | Those guests: VMID, name and state |

The `cf.pool` items are read by the agent of the node and need an agent of this version; on an older agent the discovery reports that it asks for a newer one and the other rules keep working. `cf.fs.readonly` needs an agent that reports how a file system is mounted; on an older agent the item shows *does not apply* until the agent is updated. The discovery of the file systems gives `{#FSPOOL}` next to `{#FSNAME}`, `{#FSTYPE}` and `{#FSDEVICE}`: the storage pool of a ZFS dataset on the node that holds the pool, empty otherwise.

The discovery of the storage gives, next to `{#NODE}`, `{#STORAGE}`, `{#TYPE}` and `{#SHARED}`: `{#PRIMARY}` (1 on the node that reports a shared storage), and `{#POOL}` and `{#FSNAME}` (the storage pool or the file system the storage is on, from the storage configuration of Proxmox and the file systems of the node).
