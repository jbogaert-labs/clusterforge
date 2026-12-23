# Disk space

A full disk stops services, can damage a database and pauses a VM that can no longer write. The shipped templates watch every place where space can run out, warn ahead when it fills at the current pace, and raise the highest severity when it really is about to be full. Monitoring only reports: it never deletes anything.

## What is watched

| Space | Template | Where the numbers come from |
| --- | --- | --- |
| Every file system on a disk of a node | *ClusterForge Linux-basis* (and every template built on it) | The ClusterForge agent |
| Every storage of a Proxmox node | *ClusterForge Proxmox VE* | The Proxmox inventory ClusterForge keeps; no agent needed |
| A VM that stands still | *ClusterForge Proxmox VE* | The same inventory, also for a VM without an agent |

## The four steps

Each file system and each storage gets the same rules. A rule depends on the worse ones, and the level on the pace, so a disk that fills up tells one story: a disk that jumps to full raises one alert, not four, and a level that is passed while a pace problem is open is in the problem list without an alert of its own. It is reported when the pace problem closes with the level still too high.

| Rule | Severity | When |
| --- | --- | --- |
| *bijna vol* (almost full) | High | Above 90% for 5 minutes (a storage: 15 minutes) |
| *loopt vol* (filling up) | High | The usage kept rising during the last six hours and reaches 100% within a day at that pace |
| *loopt snel vol* (filling up fast) | Disaster | The usage kept rising during the last half hour and reaches 100% within six hours at that pace |
| *is vol* (full) | Disaster | At 98% or more for 3 minutes (a storage: 5 minutes) |

File systems keep their warning at 80% (*raakt vol*) and the rules for inodes.

The two pace rules use `timeleft()` with the fit `"steady"` (see [Data analysis](monitoring-analysis.md)): only usage that rose during the whole period counts, so one large file, a backup that ends or a download is not a pace. Their alert shows the time left at this pace and the usage, for example `Last value: 2h 44m; 96.2 %`.

A pace problem closes when the usage no longer heads for full over a longer period (a pause in the writing does not close it), or as soon as the usage dropped a full percent below its peak, because somebody made room. It stays open while the disk is at its full mark: the disk did not stop filling, it has nowhere left to go.

After a restart of the server a pace rule waits until it has seen its whole period again. The level rules work at once.

## The same space, one problem

Space is often visible in more than one place. The rules are set up so that one of them reports it:

- **A ZFS dataset on the node that holds the pool** does not get the rules *loopt vol*, *loopt snel vol* and *is vol*: that space belongs to the pool. A ZFS dataset inside a container is the disk of that container, with its own quota, and gets all rules.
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

## Thresholds

All thresholds are macros of the template. Change one for a single disk with a macro context on the host or the template, such as `{$VFS.FS.PUSED.MAX.FULL:"/mnt/media"}` = `99.5`.

| Macro | Default | Meaning |
| --- | --- | --- |
| `{$VFS.FS.PUSED.MAX.WARN}` | 80 | File system: warning |
| `{$VFS.FS.PUSED.MAX.CRIT}` | 90 | File system: almost full |
| `{$VFS.FS.PUSED.MAX.FULL}` | 98 | File system: full |
| `{$VFS.FS.FULL.TIME.CRIT}` | 6h | File system: term of *loopt snel vol*; `0` turns the rule off |
| `{$VFS.FS.FULL.TIME.WARN}` | 1d | File system: term of *loopt vol*; `0` turns the rule off |
| `{$PVE.STORAGE.PUSED.MAX}` | 90 | Storage: almost full |
| `{$PVE.STORAGE.PUSED.MAX.FULL}` | 98 | Storage: full |
| `{$PVE.STORAGE.FULL.TIME.CRIT}` | 6h | Storage: term of *loopt snel vol*; `0` turns the rule off |
| `{$PVE.STORAGE.FULL.TIME.WARN}` | 1d | Storage: term of *loopt vol*; `0` turns the rule off |

The context of a file system is its mount point, that of a storage its name.

## Items

| Key | Value |
| --- | --- |
| `vfs.fs.size[<mount>,pused]` | Usage of a file system in percent, as `df` shows it |
| `pve.storage.pused[<node>,<storage>]` | Usage of a Proxmox storage in percent |
| `pve.guests.count[<state>,...]` | Number of guests of the Proxmox node in one of these states |
| `pve.guests.list[<state>,...]` | Those guests: VMID, name and state |

The discovery of the storage gives, next to `{#NODE}`, `{#STORAGE}`, `{#TYPE}` and `{#SHARED}`: `{#PRIMARY}` (1 on the node that reports a shared storage), and `{#POOL}` and `{#FSNAME}` (the storage pool or the file system the storage is on, from the storage configuration of Proxmox and the file systems of the node).
