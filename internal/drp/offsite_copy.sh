#!/bin/bash
# Copy off-site of the backups of one storage, written by ClusterForge
# (disaster recovery plan).
#
# Run it as root on the Proxmox Backup Server elsewhere, in a terminal:
#
#     bash @FILE@
#
# It makes that server fetch the backups itself, once a day, from the backup
# server on the site of ClusterForge. No server there gets a way in here, so
# nothing there can delete the copy. It takes encrypted backups only, keeps
# what is deleted on the other side, and prunes the copy by its own rules in
# a namespace of its own.
#
# It makes or updates one remote and three jobs (sync, prune and verify)
# whose names start with the name of the remote below, and it touches
# nothing else. Run it again when the choice in ClusterForge changed. It
# holds no secret: it asks for the secret of the token.
set -euo pipefail

# @SETTINGS@

sync_job="$remote-sync"
prune_job="$remote-prune"
verify_job="$remote-verify"
comment="ClusterForge: copy off-site of storage $storage"
manager=proxmox-backup-manager

say() { printf '%s\n' "$*"; }
die() {
    printf 'Stopped: %s\n' "$*" >&2
    exit 1
}

[ "$(id -u)" = 0 ] || die 'run this as root.'
command -v "$manager" >/dev/null 2>&1 || die "this is not a Proxmox Backup Server: $manager is missing."
version=$(dpkg-query -W -f='${Version}' proxmox-backup-server 2>/dev/null || true)
[ -n "$version" ] || die 'the package proxmox-backup-server is not installed here.'
dpkg --compare-versions "$version" ge 3.4 ||
    die "Proxmox Backup Server $version is too old: fetching encrypted backups only needs 3.4 or newer."
"$manager" datastore show "$store" >/dev/null 2>&1 ||
    die "datastore $store does not exist on this server. Make it first and run this again."
# CF_COPY_STDIN=1 reads the secret from standard input, for automation.
[ -t 0 ] || [ -n "${CF_COPY_STDIN:-}" ] || die 'run this in a terminal: it asks for the secret of the token.'

# The namespace of the copy has to be the copy's own: its prune job prunes
# everything in it. When it holds backups already and the sync job of this
# copy did not put them there, ask before anything is made.
ours=''
if job=$("$manager" sync-job show "$sync_job" --output-format json 2>/dev/null); then
    into_store="\"store\"[[:space:]]*:[[:space:]]*\"${store//./\\.}\""
    into_ns="\"ns\"[[:space:]]*:[[:space:]]*\"${ns//./\\.}\""
    if [[ $job =~ $into_store ]] && [[ $job =~ $into_ns ]]; then ours=1; fi
fi
if [ -z "$ours" ] && command -v proxmox-backup-debug >/dev/null 2>&1; then
    held=$(proxmox-backup-debug api get "/admin/datastore/$store/groups" --ns "$ns" --output-format json 2>/dev/null || true)
    held=${held//[[:space:]]/}
    if [ -n "$held" ] && [ "$held" != '[]' ]; then
        say "Warning: namespace $ns in datastore $store holds backups already, and this copy did not put them there."
        say "The prune job of the copy keeps $keep_daily daily, $keep_weekly weekly and $keep_monthly monthly backups of a guest in that namespace and removes the rest."
        answer=''
        read -r -p 'Use this namespace anyway? [y/N] ' answer || true
        case "$answer" in
        y | Y | yes | Yes) ;;
        *) die 'nothing was made or changed. Give the copy a namespace of its own in ClusterForge and fetch the script again.' ;;
        esac
    fi
fi

# The remote: how this server reaches the backup server it fetches from.
remote_args=(--host "$host" --auth-id "$auth_id")
remote_drop=()
if [ -n "$port" ]; then remote_args+=(--port "$port"); else remote_drop+=(--delete port); fi
if [ -n "$fingerprint" ]; then remote_args+=(--fingerprint "$fingerprint"); else remote_drop+=(--delete fingerprint); fi
secret=''
if "$manager" remote show "$remote" >/dev/null 2>&1; then
    say "Remote $remote exists. Give the secret of the token again, or press Enter to keep the one it has."
    read -r -s -p "Secret of $auth_id: " secret || true
    say
    [ -z "$secret" ] || remote_args+=(--password "$secret")
    "$manager" remote update "$remote" "${remote_args[@]}" ${remote_drop[@]+"${remote_drop[@]}"}
    say "Remote $remote updated."
else
    read -r -s -p "Secret of $auth_id: " secret || true
    say
    [ -n "$secret" ] || die 'no secret given.'
    "$manager" remote create "$remote" "${remote_args[@]}" --password "$secret" --comment "$comment"
    say "Remote $remote made."
fi
unset secret

# Does this server reach the other one, and may the token read there?
doubt=''
if command -v proxmox-backup-debug >/dev/null 2>&1; then
    say "Asking $host which datastores the token may read ..."
    if seen=$(proxmox-backup-debug api get "/config/remote/$remote/scan" --output-format json 2>&1); then
        listed="\"store\"[[:space:]]*:[[:space:]]*\"${source_store//./\\.}\""
        if [[ $seen =~ $listed ]]; then
            say "It may read datastore $source_store."
        else
            doubt="the token does not see datastore $source_store on $host."
        fi
    else
        say "$seen"
        doubt="this server could not ask $host. Check the address, the fingerprint, the token, its secret and the firewall in between."
    fi
fi
if [ -n "$doubt" ]; then
    say "Warning: $doubt"
    answer=''
    read -r -p 'Make the jobs anyway? [y/N] ' answer || true
    case "$answer" in
    y | Y | yes | Yes) ;;
    *) die 'the remote is kept, and no job was made or changed. Run this again when it is solved.' ;;
    esac
fi

# The namespace of the copy, before the jobs that work in it. A refusal does
# not matter: it exists already, or the first sync makes it.
if command -v proxmox-backup-debug >/dev/null 2>&1; then
    proxmox-backup-debug api create "/admin/datastore/$store/namespace" --name "$ns" >/dev/null 2>&1 || true
fi

# The sync job: fetch every day, encrypted backups only, and keep what is
# gone on the other side.
sync_args=(--store "$store" --ns "$ns" --remote "$remote" --remote-store "$source_store" --schedule "$schedule"
    --remove-vanished false --encrypted-only true --max-depth 0 --comment "$comment")
sync_drop=()
if [ -n "$source_ns" ]; then sync_args+=(--remote-ns "$source_ns"); else sync_drop+=(--delete remote-ns); fi
if [ -n "$rate_in" ]; then sync_args+=(--rate-in "$rate_in"); else sync_drop+=(--delete rate-in); fi
if [ "${#groups[@]}" -gt 0 ]; then
    for group in "${groups[@]}"; do sync_args+=(--group-filter "$group"); done
else
    sync_drop+=(--delete group-filter)
fi
if "$manager" sync-job show "$sync_job" >/dev/null 2>&1; then
    "$manager" sync-job update "$sync_job" "${sync_args[@]}" ${sync_drop[@]+"${sync_drop[@]}"}
    say "Sync job $sync_job updated."
else
    "$manager" sync-job create "$sync_job" "${sync_args[@]}"
    say "Sync job $sync_job made."
fi

# The prune job: how long the copy keeps a backup. It only looks at the
# namespace of the copy.
prune_args=(--store "$store" --ns "$ns" --max-depth 0 --schedule daily --comment "$comment")
prune_drop=()
if [ "$keep_daily" -gt 0 ]; then prune_args+=(--keep-daily "$keep_daily"); else prune_drop+=(--delete keep-daily); fi
if [ "$keep_weekly" -gt 0 ]; then prune_args+=(--keep-weekly "$keep_weekly"); else prune_drop+=(--delete keep-weekly); fi
if [ "$keep_monthly" -gt 0 ]; then prune_args+=(--keep-monthly "$keep_monthly"); else prune_drop+=(--delete keep-monthly); fi
if "$manager" prune-job show "$prune_job" >/dev/null 2>&1; then
    "$manager" prune-job update "$prune_job" "${prune_args[@]}" ${prune_drop[@]+"${prune_drop[@]}"}
    say "Prune job $prune_job updated."
else
    "$manager" prune-job create "$prune_job" "${prune_args[@]}"
    say "Prune job $prune_job made."
fi

# The verify job: check every new backup of the copy, and every backup again
# after 30 days.
verify_args=(--store "$store" --ns "$ns" --max-depth 0 --schedule daily --ignore-verified true --outdated-after 30
    --comment "$comment")
if "$manager" verify-job show "$verify_job" >/dev/null 2>&1; then
    "$manager" verify-job update "$verify_job" "${verify_args[@]}"
    say "Verify job $verify_job updated."
else
    "$manager" verify-job create "$verify_job" "${verify_args[@]}"
    say "Verify job $verify_job made."
fi

say
say "Done. This server fetches the backups every day at $schedule, by its own clock, into $store, namespace $ns."
say "To start the first copy now:  $manager sync-job run $sync_job"
say 'Space of pruned backups comes free at the next garbage collection: check that the datastore has a schedule for it.'
