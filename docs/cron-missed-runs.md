# Missed runs of scheduled tasks

A scheduled task that fails opens an incident. A task that does not run at all fails nothing: the backup that stopped running two weeks ago is silent. The plugin *Watch scheduled tasks* opens an incident for a run that did not happen.

The plugin is experimental and off until you turn it on under *Settings → Plugins*. It needs no other plugin. Timers and managed jobs are watched with the agents you have. Lines of cron need agents of the version that brought this plugin or newer, because those tell the server which time zone their node keeps: update them under *Nodes → Update agents*.

## What counts as a missed run

| Task | Missed when | What usually causes it |
| --- | --- | --- |
| A systemd timer | The moment systemd itself promised for the next run has passed by ten minutes, and the timer did not start | The machine was off at that moment and the timer has no `Persistent=true`, so it does not catch up. Or the timer is enabled but stopped |
| A line of cron, in `/etc/crontab`, `/etc/cron.d` or the crontab of a user | The last run that cron logged is on the schedule, and the next moment of the schedule has passed by ten minutes without a new run | cron does not run any more, or the machine was off: cron does not catch up either |
| A managed cron job | No node started it at the scheduled moment | No node held the virtual address then, or the job never reached the node |

A task stays missed until it runs again. The first run that did not happen is the one the incident names, also when later runs do not happen either.

Not watched:

- Tasks of packages, such as `apt-daily.timer` or a file of a package in `/etc/cron.d`. The page hides them by default as well.
- A task that is turned off.
- The scripts in `/etc/cron.hourly`, `cron.daily`, `cron.weekly` and `cron.monthly`: `run-parts` does not log each script, so there is nothing to go by.
- A timer without a calendar time, one that only has `OnBootSec=` or `OnUnitActiveSec=`, and a line with `@reboot`.
- The timer that a managed job puts on a node. The job itself is watched.

## When ClusterForge says nothing

A false alarm about a backup is worse than a late one, so the server only calls a run missed when it can tell.

- **A run from before the task was watched.** Watching begins when you turn the plugin on, when a task appears on a node and when a task is turned on. A run that was due before that does not count: the task can have been off then. So a task that was off for a week does not come back with a week of missed runs, and turning the plugin on does not rake up the past. Its first moment after that does count.
- **Work on a node.** While a node is not in service (in maintenance, draining, being rolled out) nothing is judged, and a run that was due then does not count afterwards. ClusterForge puts a node in maintenance itself while it updates it. A run that was missed before the work stays missed.
- **A line of cron on a node whose time zone is not known.** cron reads a schedule in the time zone of its node, so the server reads it in that zone too. Read in another one, a job for office hours looks missed every evening. An agent that does not tell the zone is an older one: the lines of cron on its node are not judged, its timers are.
- **A line of cron of which no run was ever seen.** cron writes the start of every job to the journal and the agent reads it there. Where it does not, or where a line never ran yet, nothing shows that its runs can be seen at all.
- **A last run that is not on the schedule.** The server then cannot tell when the next run was due. That happens when another line starts the same command, when the crontab sets a time zone of its own, and the night the clock changes.
- **An agent that knows less than the server already saw.** After a restart the agent reads eight days of journal back. A line that runs less often than that is judged again once its next run was seen. What was missed before the restart stays missed.
- **A node that does not answer.** Nothing is decided while it is away. When it is back, the server sees what happened: a timer that did not catch up is missed, one that did ran late.
- **A managed job while a node that can run it does not answer**, or has a clock that is more than two minutes off. A node that was away hands in the runs it kept when it is back, so a missed run also has to be seen in two rounds, five minutes apart.

The times a node reports are compared with the clock of that node, not with the server's. A node whose clock is twenty minutes behind starts its timer twenty minutes late by the server's clock, and that is on time.

## The incident

The incident is called *Cron job … did not run on time*, with the run that did not happen as its reason, and for a task that was found on a node the file it is in:

> Cron job /usr/local/bin/backup.sh on nas1 did not run on time
>
> the run of 25/12 03:00 did not happen (backup.timer)

It behaves as the incident of a task that failed:

- Its severity is *low*. ClusterForge sends a notification for it when *Incidents* under *Settings → Notifications* is set to *All incidents*; with *High and critical* it only shows under *Incidents*.
- With the plugin [One list of problems](monitoring-one-list.md) on it is also a problem under *Monitoring → Problems*.
- A task that failed and then did not run has one incident, with both reasons.
- Tasks of the same cluster or on the same Proxmox host that are missed within ten minutes of each other share one incident. That is what you get when cron stops on a node.
- A managed job whose box *Open an incident when the job fails* is off opens no incident for a missed run either.
- It ends when the task runs again, when the task is turned off or removed, and when the plugin is turned off. It also closes while its node is out of service, and returns afterwards when the task has still not run.

What counts as running again:

- For a managed job, *Run now*.
- For a timer, its next run, and also its service when you start that by hand. That last one does not count as long as the timer has not fired itself since the machine started.
- For a line of cron, only a run that cron starts. A command you run by hand in a shell is not logged by cron, so the incident ends at the next run on the schedule.

## On the page

*Cron jobs* shows *run missed* next to the node where it happened, with the run that did not happen when you point at it, and the number of missed tasks in the heading of the cluster. Managed jobs showed a missed run there before; that has not changed, and it shows with the plugin off too.

## Limits

- It takes ten to fifteen minutes before a missed run is seen: ten minutes of margin, and the nodes are read every five minutes. A managed job takes five minutes more.
- A timer on a systemd older than version 251 reports no times, so it is not watched.
- A timer with `RandomizedDelaySec=` gets a new delay when systemd reloads. When that happens in the last minutes before the timer would start, the server still holds it to the old moment and can call the run missed; it is over when the timer starts.
- Two lines of cron that start the same command as the same user at different times share their runs. Such a line is seldom judged.
- The night the clock goes back an hour comes twice. A task with a fixed time in that hour runs at one of the two, and either counts.
