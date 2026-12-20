#!/bin/sh
# vzdump hook for the nodes of the media platform (ClusterForge template
# media-platform). On every Proxmox host with such a node, as root:
#
#   install -m 0755 vzdump-media-platform.sh /usr/local/bin/vzdump-media-platform.sh
#   echo 'script: /usr/local/bin/vzdump-media-platform.sh' >> /etc/vzdump.conf
#
# (if /etc/vzdump.conf already has a "script:", call this script from that
# script with the same arguments). A backup job can also carry it itself:
# Datacenter, Backup, the job, Advanced, or `--script` with vzdump.
#
# Why: the node has the SeaweedFS file mount (FUSE) on /srv/platform-data.
# vzdump freezes a CT for a snapshot (and in suspend mode), and a FUSE mount
# in the CT makes that hang; the host cannot enter it either (Permission
# denied). Before the backup the node detaches its mount (and hands over the
# VIP if it had it); afterwards it mounts it again. The files themselves live
# on SeaweedFS on every node and do not belong in this backup. Two nodes at
# once: the second waits (at most 2 hours) until the first is done, so the
# platform keeps running.
#
# Other guests (VMs, CTs without platform-ctl.sh) are left alone. If
# detaching fails, the backup of this one CT stops with an error instead of
# hanging.
fase=${1:-}
mode=${2:-}
vmid=${3:-}
case "$fase" in backup-start | backup-end | backup-abort) ;; *) exit 0 ;; esac
[ "${VMTYPE:-}" = lxc ] || exit 0
# In stop mode the CT is down during the backup: nothing to do.
[ "$mode" = stop ] && exit 0
case "$vmid" in '' | *[!0-9]*) exit 0 ;; esac
CTL=/usr/local/lib/clusterforge/platform-ctl.sh
pct status "$vmid" 2>/dev/null | grep -q 'status: running' || exit 0
pct exec "$vmid" -- test -x "$CTL" 2>/dev/null || exit 0
case "$fase" in
  backup-start)
    echo "media platform: detaching the mount of CT $vmid for the backup"
    exec pct exec "$vmid" -- "$CTL" backup-pauze 7200
    ;;
  *)
    echo "media platform: mounting CT $vmid again"
    # An error here does not fail the backup itself; the CT mounts again
    # after 6 hours anyway.
    pct exec "$vmid" -- "$CTL" backup-hervat || echo "media platform: mounting again failed; in CT $vmid run: $CTL backup-hervat" >&2
    exit 0
    ;;
esac
