# Disks: space and health

A full disk stops services, can damage a database and pauses a VM that can no longer write. The shipped templates watch every place where space can run out, warn ahead when it fills at the current pace, and raise the highest severity when it really is about to be full. They also watch what a disk does before it fails: the errors a ZFS pool counts, a scrub that is overdue, and what SMART says. Monitoring only reports: it never deletes anything.

## What is watched

| What | Template | Where the numbers come from |
| --- | --- | --- |
| Every file system on a disk of a node | *ClusterForge Linux-basis* (and every template built on it) | The ClusterForge agent |
| Every storage pool of a node: ZFS pools and LVM thin pools | *ClusterForge Linux-node* (and every template built on it) | The ClusterForge agent, from this version on |
| Every storage of a Proxmox node | *ClusterForge Proxmox VE* | The Proxmox inventory ClusterForge keeps; no agent needed |
| A VM that stands still | *ClusterForge Proxmox VE* | The same inventory, also for a VM without an agent |
| The errors and the scrub of every ZFS pool | *ClusterForge Linux-node* (and every template built on it) | The ClusterForge agent, from this version on |
| The health of every physical disk | *ClusterForge Linux-node* (and every template built on it) | The reading of the disks ClusterForge makes every six hours; nothing new on the node |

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

After a restart the server reads the values of the period back from VictoriaMetrics, so a pace rule works at once. Only without a metrics store, or when it does not answer at the start, a pace rule waits until it has seen its whole period again. The level rules always work at once.

## Storage pools

A pool is where the disks of guests live, and it fills up in ways `df` does not show: snapshots that hold on to old data, thin volumes that grow, metadata. The agent of the node reads its ZFS pools and its LVM thin pools; a pool is named as `zpool` names it (`rpool`) or as `vg/pool` (`pve/data`). In a container there are no pools: they belong to the host.

| What | ZFS pool | LVM thin pool |
| --- | --- | --- |
| Usage | Used and available space of the root dataset: what can still be written, after parity and reservations. `zpool list` counts raw disk space and shows another number. | The data of the pool in use |
| Metadata | Part of the pool | Counted apart: a thin pool with room for data stops when its metadata is full |
| State | `ONLINE`, `DEGRADED`, `FAULTED`, `SUSPENDED`, ... | Not reported |
| Snapshots | The space only snapshots still hold, per dataset, with the number of snapshots and the age of the oldest | The number of snapshots and the age of the oldest |
| Errors and scrub | Data errors, the error counts of the disks, what the last scrub left and how long ago it was: see [below](#errors-and-the-scrub-of-a-zfs-pool) | Not reported: a thin pool has neither |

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

### Errors and the scrub of a ZFS pool

A pool that is `ONLINE` can still hold blocks it cannot read back. Only a scrub finds those, and only the error counts show a disk that starts to fail while the pool still works. The agent reads both from `zpool status`.

| Rule | Severity | When |
| --- | --- | --- |
| *gegevens beschadigd* (data damaged) | High | The pool knows of data errors: blocks it could not read or repair. `zpool status -v` names the files or volumes. The count only goes down once they are gone or restored and a scrub after that is done |
| *de laatste scrub liet fouten achter* (the last scrub left errors) | High | The last scrub that finished could not repair everything. The problem stays until a next scrub finishes without errors |
| *een schijf telt fouten* (a disk counts errors) | Average | A disk of the pool counted read, write or checksum errors. The pool made up for them with its other disks. The counts stay until `zpool clear <pool>` or a restart of the node |
| *te lang niet gescrubd* (not scrubbed for too long) | Warning | The pool was not scrubbed for more than 40 days |

One fault tells one story here too. Damaged data says more than the scrub that found it or the disk that caused it, so those two rules wait behind *gegevens beschadigd*. A disk that counts errors in a pool that already lost a disk waits behind *is gedegradeerd*, and all four wait behind *is uitgevallen*. A rule that waits is in the problem list without an alert of its own; it is reported when the rule it waited for closes while it is still true.

The alert shows the number: `Last value: 4` for a disk that counted four errors, `Last value: 41d 12h` for a pool without a scrub.

`zpool` keeps one scan per pool and shows only that one. That decides what can be said:

| The scan `zpool status` shows | Errors after the last scrub | Time since the last scrub |
| --- | --- | --- |
| A scrub that finished | Its number of errors | Since it finished |
| A scrub that runs | Does not apply; a problem of the scrub before it stays as it was | 0 |
| A scrub that was canceled or paused | Does not apply | Since it was stopped |
| A resilver, or a scrub of the known errors only (`zpool scrub -e`) | Does not apply | Since that scan |
| None: the pool never had a scan | Does not apply | Since the pool was made |

After a resilver or a scrub that was stopped the time counts from that moment, because the result of the scrub before it is no longer shown. *Te lang niet gescrubd* can therefore come late and never too early.

Debian and Proxmox schedule a scrub of every pool on the second Sunday of the month (`/etc/cron.d/zfsutils-linux`), so two scrubs are at most five weeks apart and the default of 40 days leaves room for a scrub that takes days. A pool that is scrubbed less often gets a term of its own: `{$POOL.SCRUB.AGE.MAX:"tank"}` = `100d`. `0` turns the rule off for that pool.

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

## The health of the disks

ClusterForge reads the physical disks of a node every six hours: on a Proxmox host through the API of Proxmox, on any other machine with disks of its own with `smartctl` (smartmontools must be installed there). It alerts itself when SMART reports a failure, and when an SSD has used 70, 80 and 90% of its lifetime. That has not changed.

The template *ClusterForge Linux-node* shows the same reading as items of the host, with a history, next to its other checks. Nothing new runs on the node and the agent needs no update for it.

| Item | Value |
| --- | --- |
| *SMART-uitslag* (SMART result) | What SMART says: `PASSED`, `OK`, `UNKNOWN`, `FAILED`, ... |
| *verbruikte levensduur* (lifetime used) | The part of its lifetime an SSD has used, in percent. A hard disk, or an SSD that does not report it, has no such item |
| *pad* (path) | Where the disk is now: `/dev/sda` |

A disk is named after its model and serial number, and its items carry the serial number in their key. The kernel can hand out `/dev/sda` and `/dev/sdb` in another order after a reboot; the disk keeps its history and its problems. A disk without a serial number is named after its path.

Two rules put a disk in the problem list. Both are informational: ClusterForge sends the alert itself, so the rule sends none. It shows on the host what is wrong now, with a start and an end.

| Rule | Severity | When |
| --- | --- | --- |
| *SMART meldt een fout* (SMART reports a failure) | Information | SMART says something other than `PASSED`, `OK` or `UNKNOWN`. The problem shows what it says and where the disk is: `FAILED!; /dev/sdb` |
| *levensduur grotendeels verbruikt* (lifetime largely used) | Information | An SSD has used 70% or more of its lifetime: `71 %; /dev/nvme0n1` |

- A problem closes when the reading is in order again, or about a day after the disk left the node: a disk that was replaced takes its items and its problems with it.
- When the disks of a node were not read for more than a day (the node is offline, or `smartctl` is gone), the items show *does not apply* with how long ago the last reading was, instead of an old value. That does not count as a check that fails: a node that was off for days comes back with an old reading. An open problem stays as it was.
- A container or a VM has no disks of its own, so nothing is discovered there.
- A disk that is allowed to wear further gets a threshold of its own, with its serial number as context: `{$DISK.USED.MAX:"S5Y1NX0R123456"}` = `85`.
- With the plugin [One list of problems](monitoring-one-list.md) on, the alert of ClusterForge itself is in the list too, as an alarm without an end that you close by hand. The informational problem next to it shows whether the fault is still there.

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
| `{$POOL.SCRUB.AGE.MAX}` | 40d | ZFS pool: time without a scrub; `0` turns *te lang niet gescrubd* off |
| `{$DISK.USED.MAX}` | 70 | Disk: part of the lifetime of an SSD that is used, in percent |
| `{$PVE.STORAGE.PUSED.MAX}` | 90 | Storage: almost full |
| `{$PVE.STORAGE.PUSED.MAX.FULL}` | 98 | Storage: full |
| `{$PVE.STORAGE.FULL.TIME.CRIT}` | 6h | Storage: term of *loopt snel vol*; `0` turns the rule off |
| `{$PVE.STORAGE.FULL.TIME.WARN}` | 1d | Storage: term of *loopt vol*; `0` turns the rule off |

The context of a file system is its mount point, that of a storage pool and of a storage its name: `{$POOL.PUSED.MAX:"rpool"}`. The context of a disk is its serial number, or its path when it has none.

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
| `cf.pool.zfs[<pool>,errors]` | Data errors a ZFS pool knows of: blocks it could not repair |
| `cf.pool.zfs[<pool>,device.errors]` | Read, write and checksum errors counted on the disks of a ZFS pool, summed |
| `cf.pool.zfs[<pool>,scrub.errors]` | Errors the last scrub that finished left unrepaired |
| `cf.pool.zfs[<pool>,scrub.age]` | Seconds since a ZFS pool was last scrubbed |
| `cf.disk.discovery` | The disks ClusterForge reads on the node: `{#DISK}` (the serial number, or the path), `{#DISKNAME}` (model and serial number), `{#DISKTYPE}` (`ssd`, `hdd`, `nvme`) and `{#DISKWEAR}` (1 when the disk reports its wear) |
| `cf.disk[<disk>,health]` | What SMART says about a disk |
| `cf.disk[<disk>,used]` | The part of its lifetime an SSD has used, in percent |
| `cf.disk[<disk>,path]` | Where the disk is now |
| `pve.storage.pused[<node>,<storage>]` | Usage of a Proxmox storage in percent |
| `pve.guests.count[<state>,...]` | Number of guests of the Proxmox node in one of these states |
| `pve.guests.list[<state>,...]` | Those guests: VMID, name and state |

The `cf.pool` items are read by the agent of the node and need an agent of this version; on an older agent the discovery reports that it asks for a newer one and the other rules keep working. The `cf.pool.zfs` items came later: an agent that knows the pools but not these four values shows them as *does not apply* until it is updated, and the space rules of the pool work as before. The `cf.disk` items are read by the server from the reading it already keeps. `cf.fs.readonly` needs an agent that reports how a file system is mounted; on an older agent the item shows *does not apply* until the agent is updated. The discovery of the file systems gives `{#FSPOOL}` next to `{#FSNAME}`, `{#FSTYPE}` and `{#FSDEVICE}`: the storage pool of a ZFS dataset on the node that holds the pool, empty otherwise.

The discovery of the storage gives, next to `{#NODE}`, `{#STORAGE}`, `{#TYPE}` and `{#SHARED}`: `{#PRIMARY}` (1 on the node that reports a shared storage), and `{#POOL}` and `{#FSNAME}` (the storage pool or the file system the storage is on, from the storage configuration of Proxmox and the file systems of the node).
