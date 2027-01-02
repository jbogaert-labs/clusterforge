# Disaster recovery plan

A disaster recovery plan (DRP) answers three questions before anything goes wrong: what do I lose, how long does recovery take, and what do I do in which order. ClusterForge already knows much of what such a plan needs: which app depends on which, where every node runs, how old the backups are and how long a restore took in the sandbox.

The plugin *Disaster recovery plan (DRP)* puts a plan on top of that. It is experimental and off until you turn it on under *Settings → Plugins*.

The plan starts with the apps: how important each one is, how long it may be down and how much data it may lose. Everything else in a plan is measured against those three values, so they come first. On top of that come the scenarios: for every kind of disaster which apps fail and which keep working, the steps that bring them back in order, how long those take and how much data is gone. For the disasters that take everything the plan also needs to know where the backups stand, and you tell it that. There you also choose what belongs in a copy off-site, and see how large it is and how long sending it takes. Last come the gaps: what is missing today for an app to come back the way the plan says.

## Apps

An app is a cluster, or a node without a cluster. A node that belongs to a cluster is part of the app of that cluster. A Proxmox host is not an app: how much its failure matters follows from what runs on it.

The firewall (OPNsense), the backup server (Proxmox Backup Server), a storage server (TrueNAS) and ClusterForge itself are apps like any other. The plan knows what they are, and proposes their importance from that. ClusterForge recognises itself by the template of its cluster, or by the guest this server runs on.

A node that is decommissioned is left out.

### VMs and containers that are not in the plan

A VM or container in Proxmox is in the plan when the node that runs on it is part of an app. Some are not: a VM without an agent, a VM whose node is not linked to it yet, or one whose node was decommissioned. The plan cannot say how important those are and names them in no recovery, so the page lists them apart under *not in the plan*, with the host they are on and whether they run. Install the agent on such a VM, or link it to its node under *Proxmox*, and it gets an importance and targets like every other app.

Templates and the sandboxes of the backup check are left out: there is nothing to plan for.

## Importance, RTO and RPO

Every app has one of three levels of importance. Each level comes with a proposal for two targets:

- **RTO**, the recovery time: how long the app may be down.
- **RPO**, the data loss: how much data the app may lose, as the time between the last usable backup and the moment things went wrong.

| Importance | What it means | Proposed RTO | Proposed RPO |
| --- | --- | --- | --- |
| Critical | Without it other apps do not work, or recovery itself gets hard. It comes back first | 1 hour | 26 hours |
| Important | You notice at once when it is down. It follows as soon as what is critical works again | 4 hours | 26 hours |
| Can wait | It can wait until the rest works again | 3 days | 8 days |

The numbers follow what ClusterForge already used: 1 hour and 26 hours are the targets of a prod cluster without targets of its own (a nightly backup with some room), and 8 days is the oldest backup the backup check accepts when nobody chose otherwise. They are a starting point. You change them per app.

A target of 0 means that there is no target.

## What ClusterForge proposes

ClusterForge proposes an importance for every app and says why, in this order:

| App | Proposal |
| --- | --- |
| ClusterForge itself | Critical: without it there is no monitoring, no alert and no help with the recovery |
| The firewall | Critical: everything behind it depends on it |
| The backup server | Critical: without it nothing can be restored |
| An app that a prod app does not work without | Critical, with the names of those prod apps |
| A storage server | Important; choose the importance by what is stored on it |
| Another prod cluster | Important |
| A cluster in test or lab | Can wait until prod works again |
| Another node without a cluster | Can wait: ClusterForge does not know its environment |

Which app does not work without which comes from the dependencies (*Infrastructure → Map → Dependencies*). Only a dependency that someone confirmed and that is hard counts: without a soft dependency an app keeps working, and a suggestion nobody looked at is no ground for a plan. An app is also needed by a prod app through another app: when the shop needs the login service and the login service needs the database, the database is critical as well.

If a proposal looks wrong, check the dependencies first. A missing or unconfirmed dependency is the usual reason.

## Confirming and changing

Go to *Maintenance → Disaster recovery plan*. The page shows the apps per level of importance, with for each app its targets, why ClusterForge proposes what it proposes, which apps it needs and which apps need it.

A value nobody confirmed yet is marked as a *proposal*. As an administrator you can:

- **Confirm** an app: its proposal is kept as it shows.
- **Change** an app: choose another importance, or type other targets in minutes, hours or days. A target that still was the proposal of the old level follows to the proposal of the new level; a target you typed yourself stays.
- **Back to proposal**: forget what was chosen for the app.
- **Accept all proposals**: confirm every app that still shows a proposal in one go. What you chose yourself stays as it is.

Until you choose, the plan works with the proposal. Once a value is confirmed it stays, also when the dependencies change later. The page then shows next to it what ClusterForge would propose now.

Every signed-in user can read the plan. Only an administrator changes it.

## The targets of a cluster and its DR rehearsal

The RTO and RPO of a cluster are the same two numbers as the targets of its DR rehearsal (the page of the cluster, under *Disaster drills*). Change them in either place and the other shows the same, so the plan and the rehearsal never compare with different targets.

Two things follow from that:

- As long as the targets of a cluster are a proposal, its DR rehearsal keeps comparing with the default of its environment: 1 hour and 26 hours for prod, no target for test and lab. Confirming the proposal makes it the target of the rehearsal too.
- *Back to proposal* makes the cluster follow the default of its environment again.

The targets of a node without a cluster are kept by the plan itself.

## Scenarios

The tab *Scenarios* of the page works out what a disaster does: which apps fail, which work with limitations and which keep working, and how you get them back. The plan works it out as if everything is healthy now: a plan is about how things are built, not about what happens to be down today. It is a calculation. Nothing is stopped, restored or changed.

There are nine scenarios:

| Scenario | What fails | You choose |
| --- | --- | --- |
| Node broken | One VM, container or server | The node |
| Proxmox host broken | A host, with every guest on it | The host |
| Storage broken | A storage in Proxmox, with the disks on it | The storage. A shared storage is one part, a local storage a part per host |
| Database damaged | The data of one app | The app. The apps with a database ClusterForge knows come first |
| Network or firewall gone | The whole network (the switch or router), the firewall, or a bridge on one host | Which of those |
| Power outage | Everything at the site at once | Nothing |
| Ransomware | Everything a compromised server reaches | Nothing |
| Fire or theft | The hardware at the site | Nothing |
| ClusterForge itself gone | The ClusterForge server and its database | Nothing |

### What happens to an app

Every app of the plan ends up in one of three lists:

- **Fails**: the app does not work. A cluster fails when all its nodes fail, when its VIP has no owner left or when its database loses its majority.
- **Works with limitations**: the app works, with fewer nodes or with less reserve.
- **Keeps working**.

With every app that is hit the page shows its importance, how long it may be down and how much data it may lose, which of its nodes fail and why, and which of its services stop. Under that it says when the app works again and how much data is gone, each against its target. See [The recovery](#the-recovery).

An app can fail while nothing of it is broken: a service of it depends hard on a service that stops. The page lists those apps apart. They work again as soon as what they need is back, so recovery starts with the apps above them. If a node of such an app is broken too, the page says that the app works with limitations once what it needs is back. Only confirmed, hard dependencies take an app down; a soft one leaves it working with limitations.

Where Proxmox HA restarts a guest on another host, the page names that host and says what the app does once HA is done.

### How the scenarios are worked out

The scenarios for a node, a host, a storage, a bridge and the firewall use the what-if of *Risk*, so both pages agree. The what-if knows on which host every guest runs, on which storage its disks are, on which bridge its network cards hang and whether Proxmox HA can restart it elsewhere. For those scenarios a link under the lists opens the what-if with the same part, where every VM, container and service is listed.

The other scenarios add what the what-if cannot know:

- **Database damaged.** The app is down whatever its nodes do. Replication copies the damage to every node, so another node or HA does not help. Every app that needs it waits for it.
- **The whole network.** Nothing is broken, but nobody reaches anything: every app counts as failed and comes back with the network.
- **The firewall.** The firewall fails. Every other app keeps running, but cannot be reached from outside or from other networks. If the plan has a second firewall, the page says that the network keeps working when that one takes over.
- **Power outage, ransomware, fire or theft.** Everything fails at once. ClusterForge does not know sites, so these scenarios count as if everything stands in one place. Ransomware counts with the worst case: every server at the site is infected, also ClusterForge and the backup server. Which backups are left after a fire or after ransomware follows from [where the backups stand](#where-the-backups-stand).
- **ClusterForge itself gone.** The apps keep working, but monitoring, alerts, automatic tasks and this plan are gone.

### What else the page shows

- **Outside the plan, these fail too**: the running VMs and containers that fail as well, but belong to no app of the plan.
- **What else you lose**: what is gone besides the apps, such as the data since the last backup, or the backups that were on the same storage.
- **ClusterForge itself**: if ClusterForge fails in the scenario, the page warns that the plan cannot be opened then. Make sure you also have it outside ClusterForge. If ClusterForge does not know where it runs, the page says so and links to the setting.
- **Notes**: what makes the outcome uncertain, such as a Proxmox connection that could not be read at the last sync.

The scenario and the part that fails are in the address of the page, so a scenario that was worked out can be opened again or passed on.

## The recovery

Under the lists the page shows the recovery of the scenario: what to do in which order, how long each step takes, and for every app that is hit when it works again and how much data is gone. A fourth counter at the top gives the total and says whether the targets are met.

### The steps

The steps follow from what the scenario breaks:

- **A node that is broken comes back from its backup.** The step names the backup the plan would restore: the newest one the scenario leaves, with the storage it is on, its size and whether Proxmox Backup Server verified it. A backup on the host or the storage that fails does not count.
- **A guest whose disks are all on shared storage needs no restore when its host fails.** It starts on another host as it was. Where Proxmox HA manages the guest, HA does that by itself and the plan only waits.
- **A node without a backup that is left is built again.** The step says why: ClusterForge knows no backup of it, every backup was on what fails, or, after a fire or a theft, every backup was on this site.
- **After ransomware a backup that a server here can delete may be gone.** The plan keeps the step that restores the node, says that it only works if a backup is left, and does not count on it.
- **An app of which nothing is broken gets no step of its own.** It works again as soon as what it needs is back. A last step lists those apps, to check.
- **Work outside ClusterForge is a step too**: repairing the network, starting the hosts after a power outage, getting new hardware, installing the hosts again after ransomware.

A step about one app links that app and, for a cluster, its runbook. A restore links *Backups*, and a step that needs the settings of a host or the firewall links the configuration backup.

The backups are the ones *Backups* shows: the list ClusterForge reads from Proxmox. The restore times come from the restores that were timed: a backup check that restored a node in the sandbox, or a restore test of one of its backups under *Backups → Proxmox*. When the last read of that list failed, as it may when things are broken, the plan works with what it read before and says so. When the list was never read, the plan says it does not know which backup there is to restore, instead of calling the node one without a backup.

### The order

1. For a host or a storage: look first whether it comes back by itself. If it does, with its disks intact, nothing is lost and the other steps are not needed.
2. Wait for Proxmox HA where it restarts guests.
3. The apps that are down and cannot wait. The infrastructure the restores lean on goes first: the storage server, the backup server and the firewall. Then the most important app, and between apps that matter as much the one with the shortest RTO.
4. The apps that work and miss a node are made whole again. Until then the next failure takes them down too.
5. The apps that can wait, down or not.

What an app does not work without always comes right before that app, however little it matters by itself. A loop in the dependencies is cut so that the most important app of the loop gets what it needs first.

### How long it takes

Every step with a duration says where the number comes from:

- **Measured**: a restore of a backup of the node passed and was timed. That is a backup check, which restores the node in the sandbox and times the restore and the boot, or a restore test under *Backups → Proxmox*, where the time runs from the start of the restore until ClusterForge sees the guest run. The plan takes the newest of those, and shows how long ago that was. A container cannot go into the sandbox, so for a container the restore test is the one that gives a number.
- **Assumption**: an estimate for work nobody can time beforehand, in the table below. The plan proposes the number, and an administrator replaces it with their own.
- **Duration unknown**: nobody timed the restore of the node, or nobody can know: building a node again, finding out when an infection began, how long the power stays out. The plan does not invent a number. Every time after such a step reads *at least*.
- **At least**: the step takes longer than what is known. That is so when a part of it has no duration, and when the restore that was timed is not the one the step does: a restore from off-site while the restore that was timed read a backup here, because the copy has to come over the line first, or a restore from a backup the plan cannot name. A backup check or a restore test that restored the backup from the storage off-site gives the real time.

| Work | What the plan proposes |
| --- | --- |
| Proxmox HA notices the failure and restarts its guests | 5 minutes |
| Start a guest with its disks on shared storage on another host | 10 minutes |
| Repair or replace a host when no other host can take its guests | 4 hours |
| Stop an app whose data is damaged | 5 minutes |
| Repair the network | 1 hour |
| Repair a bridge on a host | 30 minutes |
| Start the hosts and the storage after a power outage | 15 minutes |
| Disconnect everything after ransomware | 15 minutes |
| Get new hardware | 3 days |
| Install the hosts | 2 hours |
| Connect the off-site copy of the backups | 30 minutes |
| Install ClusterForge again and restore the dump of its database | 1 hour |

These numbers are the guess of the plan, not yours: how long new hardware takes depends on who orders it where. The same list stands under the scenarios, in the card *Assumed durations* on the tab *Scenarios*. An administrator chooses *Change* there and types what holds for them, from 1 minute to 365 days. Every scenario counts with the new number right away, and the card shows what the plan proposed next to it. *Back to proposal* in the same row returns to the number of the plan. The card also marks the assumptions the scenario on the page counts with, so you see which numbers its times lean on.

Changing an assumption changes what the plan says, and nothing else. A duration you typed is still an assumption: the step keeps that label, and only a test turns a time into a measured one.

The times add the steps up one after another: one person, one step at a time. Checks take no time in the plan.

### When an app is back, and what is lost

For every app that is hit the page gives two answers, each against the target of the app:

- **Works again after**: the time from the start until the step that brings the app back is done. An app that waits for another app is not back before that app is. The RTO is *met* when that time is within the target, *missed* when it is beyond it, and *unknown* when the time is a minimum and the part that is known still fits. An app that works with limitations has no such verdict: it was never down. For it the page says when it is whole again.
- **Data loss**: the age of the backup that is restored, as if the disaster happens now. When several nodes of an app go back, the oldest of their backups counts. No loss is expected when nothing is restored, or when a node of the app keeps its data. The loss is unknown when the plan cannot say which backup is restored or whether one is left, and everything is lost when there is no backup. The RPO is met when the age is within the target.

After ransomware the loss counts from the newest backup that is left. If the infection began before that backup was made, an older one goes back and more is gone: the step that finds out when the infection began decides that.

### What the plan does not know yet

- **Whether what was said about a storage is true.** The plan believes what is ticked on the tab *Off-site*, and knows a copy elsewhere only when Proxmox lists it.
- **How long a restore takes that nobody timed.** The plan makes no estimate from the size of a backup. Run a backup check on the node, or for a container a restore test of its backup, and the plan has a number.
- **What a DR rehearsal timed.** A rehearsal restores the nodes of a cluster at the same time and times them together. The plan counts it as a restore test that passed, and does not use its times yet.
- **How a real restore differs from the sandbox.** The measured time is the restore and the boot of one node. Catching up with a cluster, or loading a large database, comes on top.
- **Whether there is room.** The plan counts on room on another host or storage to restore to.
- **Which backup server a storage belongs to.** Proxmox says that a storage is one of a backup server, not of which one. When the backup server fails itself, the plan warns that backups on such a storage cannot be restored until it is back, and the gaps name the apps that fail together with it. With more than one backup server that can be about the other one.

## Where the backups stand

A backup only helps when it is still there after the disaster. After a fire or a theft that is a backup that stands somewhere else. After ransomware it is a backup that no server at the site could delete or overwrite. ClusterForge cannot see either, so you say it per storage, on the tab *Off-site* of the page.

The tab lists every storage Proxmox shows a backup on, per Proxmox connection, with the number of backups, the number of nodes they belong to and the age of the newest one. An administrator ticks two things per storage:

- **Is off-site**: the storage stands in another place than the servers it keeps the backups of. The scenario *Fire or theft* then restores every node from its newest backup on such a storage. A node that only has backups here is built again, and its data is gone.
- **Cannot be deleted from here**: no server at the site holds a key that can delete or overwrite the backups on it, for instance because the other side fetches them itself. The scenario *Ransomware* counts on such backups only, wherever they stand. Of a node that only has other backups the plan cannot say whether one is left, so its data loss is unknown.

The two are separate answers. A storage elsewhere that the hosts here write their backups to survives a fire, but not an attacker who holds one of those hosts. A second backup server in the same building that fetches the backups itself survives that attacker, but not the fire.

Until you say otherwise a storage counts as standing here and within reach. A plan in which nothing is ticked therefore says that a fire takes every backup, and that it cannot say what is left after ransomware.

Above the list the tab counts, for each of the two, the apps that have such a backup of every node. A link opens the scenario, which shows what it means for the other apps. While an app misses one, a second link opens the gaps, which say which app and which node.

What you tick is only kept by the plan. It changes nothing on the storage, its backups or its jobs, and ClusterForge cannot check it: the plan is as true as what is said here. Every signed-in user can read the tab, only an administrator ticks, and every change is a line in the event log.

The list comes from the backups ClusterForge reads from Proxmox, the same as *Backups* shows. A copy on a backup server elsewhere that Proxmox does not list is not in it. Add that datastore to Proxmox as a storage, with a key that can only read, and it appears here. A storage that was ticked and holds no backup any more stays in the list until the ticks are taken off.

### What goes off-site

A copy off-site is safest when a backup server elsewhere fetches the backups itself from a backup server here: no server here then holds a key that can delete the copy. Under the storages the tab has the card *What goes off-site*. There you choose which apps belong in that copy, and you see beforehand how large it is and how long the first upload takes.

- **Everything goes along until you leave an app out.** An administrator unticks an app that needs no copy elsewhere, such as a test app, or one that is built again faster than it is fetched. Only what is left out is kept, so an app that is added later goes along by itself.
- **The size** is that of the newest backup of every node on a Proxmox Backup Server here, as Proxmox lists it. For a VM that is the size of its disks, the empty part too; for a container the size of its files. A backup in a file on another kind of storage does not count, because a backup server elsewhere cannot fetch it. Neither does a backup on a storage that is ticked as off-site: it is there already. The card says per app which node has nothing to send along, and why.
- **The estimated upload time** is that size divided by the upload speed you enter: how fast backups leave the site. That is your upload speed, or the download speed at the other end when that is lower. The plan does not guess a speed. Until you enter one the card shows sizes and no times.
- **Guests outside the plan** are one line. Backups on a backup server here of VMs and containers that are no node of an app go along or stay behind as a whole. Those are guests nobody added to ClusterForge, and guests that are gone while their backups are still there.

The time is an estimate of the first copy, and it is on the safe side for what it counts. A backup server only sends the pieces the other side does not have yet and compresses them, so the newest backups usually take less than the card says. Older backups that go along come on top, each with what changed since the one before it. After the first copy only what changed is sent. The card does not subtract what already stands off-site: it says what a first copy holds.

Only an encrypted backup goes off-site, so that nobody who gets hold of the copy elsewhere can read it. Proxmox encrypts a backup on the host itself, before it goes to the backup server, when the storage of that backup server in Proxmox has a key. Proxmox says per backup whether it is encrypted, ClusterForge reads that together with the backups, and the card says how many of the backups that go along are not encrypted, and of which nodes. Those would stay behind. The size and the upload time count them anyway: that is how large the copy is once they are encrypted. To change that, give the storage of the backup server in Proxmox an encryption key: see [Storage: Proxmox Backup Server](https://pve.proxmox.com/wiki/Storage:_Proxmox_Backup_Server) in the Proxmox documentation. Every backup after that is encrypted and the older ones stay as they are. Three things to know before you do:

- **Without the key an encrypted backup cannot be restored.** Proxmox keeps the key on its hosts only. Keep a copy outside your servers, or the copy off-site is worth nothing after a fire.
- **The first encrypted backup of every guest is sent in full.** A backup server cannot reuse what it holds of the backups that were not encrypted, so the datastore grows until the old backups are pruned.
- **ClusterForge does not read or keep the key.** It keeps the fingerprint Proxmox lists with a backup, which names a key and is not the key.

A backup that was read before ClusterForge kept this is neither: the card says that it does not know yet, until the backups are read from Proxmox again.

Leaving an app out changes what the plan asks, not what a disaster does. The tab *Gaps* no longer lists a missing copy off-site for the app and names it as left out, and the two counters at the top of this tab only count the apps that go along. The scenarios *Fire or theft* and *Ransomware* do not look at the choice: they still show what is gone.

Choosing copies nothing. It changes no backup, no storage and no job: it says what the copy is to hold. Every signed-in user can read the card, only an administrator chooses, and every change is a line in the event log.

### The backup server elsewhere

Under *What goes off-site* the tab has the card *Backup server elsewhere*. It sets up the copy itself: a Proxmox Backup Server at another site that fetches the backups from a backup server here.

- **The server elsewhere fetches.** It signs in on the backup server here with a token that can only read. No server here holds a key to the server elsewhere, so whoever takes over a host, the backup server or ClusterForge here cannot delete the copy.
- **ClusterForge does not manage the server elsewhere.** It has no agent there and keeps no key to it, for the same reason. You fill in per storage how that server fetches, and ClusterForge writes a script that you run there yourself.
- **The script holds no secret.** It asks for the secret of the read token when it runs, and gives it to that server only. ClusterForge never sees it.

What you need before you start:

- A Proxmox Backup Server at another site, version 3.4 or newer, with a datastore for the copy. Older versions cannot fetch encrypted backups only.
- A way for that server to reach the backup server here on port 8007, for example a VPN. The servers here do not have to reach the server elsewhere.
- A token on the backup server here that can only read the datastore of the storage. Make it there as root:

```
proxmox-backup-manager user create cf-offsite@pbs
proxmox-backup-manager user generate-token cf-offsite@pbs pull
proxmox-backup-manager acl update /datastore/<datastore> DatastoreReader --auth-id cf-offsite@pbs
proxmox-backup-manager acl update /datastore/<datastore> DatastoreReader --auth-id 'cf-offsite@pbs!pull'
```

The second command shows the secret of the token once: keep it for the script. The user and the token both get the role, because a token can never do more than its user. *DatastoreReader* reads backups and cannot make, change or delete one.

An administrator then chooses *Set up* next to the storage and fills in two halves:

- **The backup server here**: the address on which the server elsewhere reaches it, the port when it is not 8007, the fingerprint of its certificate (on its dashboard, under *Show Fingerprint*; empty when a public authority signed the certificate), the datastore and the namespace of the storage (with the storage in Proxmox, under *Datacenter → Storage*), and the name of the read token.
- **The backup server elsewhere**: the datastore that keeps the copy, a namespace for this copy alone, the time at which it fetches every day, how many daily, weekly and monthly backups of a guest it retains, and a speed limit when you want one. The plan proposes the namespace `clusterforge`, 05:00 and 7 daily, 4 weekly and 6 monthly backups. Retain longer elsewhere than here: the copy then outlives what you only notice late.

Saving changes nothing on a backup server, a storage or a job. It is what the script is written from. *Show script* shows it, to copy or to download. Put it on the server elsewhere and run it there as root, in a terminal: `bash cf-offsite-<storage>.sh`. This is what it does:

1. It checks that it runs as root on a Proxmox Backup Server of version 3.4 or newer and that the datastore for the copy exists. If not, it stops before it changes anything.
2. It looks whether the namespace for the copy already holds backups that this copy did not put there. If so, it says so and stops before it changes anything, unless you tell it to go on: the prune job would prune those backups too.
3. It makes a *remote* that points at the backup server here, and asks for the secret of the read token.
4. It asks the backup server here which datastores the token may read. When that fails, or the datastore of the storage is not among them, it says so and makes no job unless you tell it to go on.
5. It makes the namespace of the copy and a *sync job* that fetches every day at the time you chose. The job takes encrypted backups only, takes the namespace of the storage and nothing under it, takes the guests that go along according to the card *What goes off-site*, and does not delete a backup there when it disappears here.
6. It makes a *prune job* that retains what you chose. That job only looks at the namespace of the copy, so it never touches another backup in that datastore. It is the only thing that removes backups from the copy.
7. It makes a *verify job* that checks every new backup of the copy, and every backup again after 30 days.

The remote is called `cf-`, the name of the storage (its first 14 characters) and six characters that differ per Proxmox connection, such as `cf-pbs-1a2b3c`. The three jobs carry that name with `-sync`, `-prune` and `-verify`. The script touches nothing else on that server and nothing on the backup server here. Run it again and it updates what it made; press Enter at the question and the remote keeps the secret it has. The first copy starts at the time you chose, or at once with the command the script prints at the end.

Things to know:

- **The script follows the choice at the moment you fetch it.** When you change what goes along, or an app gets another node, fetch the script again and run it again. The server elsewhere does not hear it otherwise.
- **When the guests outside the plan go along, everything in the namespace goes along except the guests of the apps you left out.** That includes backups ClusterForge does not know, such as those of a host. When they stay behind, the job only takes the guests of the apps that go along.
- **A backup that is not encrypted stays behind**, also the ones that were made before the storage got a key.
- **ClusterForge does not see the copy.** The card says *Script ready* once the settings are saved, not that the copy runs: check the sync job on the server elsewhere. The plan counts the copy once its datastore is a storage in Proxmox, with a token that can only read, and is ticked on this tab as *Is off-site* and *Cannot be deleted from here*. Proxmox keeps the encryption key per storage, so that storage needs the same key before it can restore.
- **Whoever can make backups here can still send bad ones.** The server elsewhere fetches what it is offered, so a backup with a later date that is worthless pushes a good one out once the prune job has had enough newer ones. A long retention elsewhere gives you the time to notice, and only a restore test proves that a backup can be put back.
- **The secret is on the command line of the server elsewhere for a moment**, where another user of that server could read it while the command runs. Proxmox Backup Server offers no other way to give it.
- **The time is that of the clock of the server elsewhere**, and the space of pruned backups only comes free at the next garbage collection of that datastore: give it a schedule.
- **A backup that is protected here is not protected there**: Proxmox Backup Server does not copy that mark.
- **Another namespace later starts a new copy.** When you change the namespace of the copy and run the script again, the jobs move to the new namespace. What stands in the old one stays there, and nothing prunes it any more.

Every signed-in user can read how a copy is set up. Only an administrator sets it up and gets the script, and setting up, changing and removing are each a line in the event log. *Remove settings* makes ClusterForge forget them: the jobs on the server elsewhere keep running and the copy stays.

## The gaps

A scenario says what a disaster does. A gap says what is missing today, so you can fix it before anything goes wrong. The tab *Gaps* of the page lists per app what is missing, the most important app first, and counts the apps per kind of gap. Pressing a counter narrows the list to that kind.

There are four kinds:

- **Backups miss the RPO.** ClusterForge knows no backup of a node, its newest backup is older than the app may lose, or there is usually more time between two backups than the app may lose. That last one is the rhythm of the backups: the middle one of the times between the newest backups of the node, so one extra backup by hand or one night that was missed does not count. With a rhythm that is too slow the target is missed before every next backup, also right after a backup ran.
- **No restore test that passed.** Nobody proved in the last 90 days that a backup of the node can be put back. A proof is a backup check of the node, a DR rehearsal that put the node back, or a restore test of one of its backups under *Backups → Proxmox*, each with a good result. A test that failed after the last one that passed is a gap until a later one passes. A test that broke off, was skipped or was cancelled proves nothing either way. A restore test under *Backups → Proxmox* only says whether it succeeded, so one that failed counts as failed, whatever the reason.
- **No copy off-site.** No backup of the node stands on a storage that is ticked as off-site, the newest one there is older than the app may lose, or there is a copy but a server here can delete every backup of the node. This follows what is ticked on the tab *Off-site*. While nothing is ticked there, the tab *Gaps* says so. An app that was left out of the copy off-site on that tab does not get this gap. The copy is judged by its age today: a copy that comes once a week is a gap on the days it is older than the app may lose, and not on the day it was made.
- **Everything on one host.** ClusterForge works out the scenario *Proxmox host broken* for every host and looks at what goes along: an app that is down although it has more than one node, a node whose every backup stands on the host it runs on, and an app that fails together with the backup server while every backup that is left stands on a storage of a backup server. For the backup server itself it is a gap when every backup of it stands on a storage of a backup server: if that is itself, there is nothing to put it back from.

Every gap names the nodes it holds for and, where it matters, the hosts. A number in a gap is that of the worst of those nodes.

A few rules decide what is a gap and what is not:

- A node without a backup also misses its restore test and its copy off-site. A first backup solves neither, so all three are listed.
- An app without a target for its data has nothing its backups can miss: it gets no gap for its backups or for its copy off-site. When it has backups, whether they can be put back still counts.
- An app that was left out of the copy off-site gets no gap for that copy. Under the list the tab names the apps that were left out, so a list without that gap is not taken for a copy that is there.
- An app with one node is down with its host whatever you do, so that is not a gap. Neither is what Proxmox HA restarts elsewhere, or an app that only waits for another app.
- A node whose backups could not be read is left out of the first three kinds. Without the infrastructure the fourth kind is left out. The tab says both.

Under the list the tab says per kind what to do about it, with a link to where you do it. The tab itself tests nothing and changes nothing. It is worked out from the backups Proxmox lists, the tests that already ran, what is ticked about the storages, which apps go along to the copy off-site and the scenario of every host. Every signed-in user can read it.

## What the plan does not do

The plan only reads. It starts no restore, changes no backup and no backup job, and touches no node or storage. A scenario and its recovery are worked out from what ClusterForge knows: nothing is stopped or restored to see what happens. The only things the plan writes are its own choices, the assumed durations, what was said about a storage, what goes along to the copy off-site, how a backup server elsewhere fetches it and, for a cluster, the two targets. The script for the backup server elsewhere is run by you, on that server: ClusterForge sends nothing there.

## Turning the plugin off

The page and the API go away. What you chose stays stored and is there again when you turn the plugin back on. The targets of a cluster keep counting for its DR rehearsal.

## API

Under `/api/v1`, with the plugin on:

| Call | What it does |
| --- | --- |
| `GET /drp/apps` | The apps with the importance and the targets that count now, which of them were chosen, what ClusterForge proposes and why, and which apps they need. Also the three levels with their proposed targets, and the VMs and containers that are not in the plan. For every signed-in user |
| `PUT /drp/apps/{kind}/{id}` | Chooses the importance and the targets of an app (administrators): `tier` (`critical`, `important` or `deferrable`), `rto_minutes` (0 to 10080) and `rpo_hours` (0 to 8760). `kind` is `cluster` or `node` |
| `DELETE /drp/apps/{kind}/{id}` | Forgets what was chosen for an app (administrators) |
| `POST /drp/apps/accept` | Confirms every proposal that is still open (administrators). Answers 503 when the dependencies could not be read at that moment, because the proposals would then differ from what the page showed |
| `GET /drp/scenarios` | The nine scenarios, each with the parts that can fail in it. For every signed-in user |
| `GET /drp/storages` | The storages that hold backups, per Proxmox connection, with what was said about each (`offsite`, `immutable`), the number of backups and nodes, and how many apps have a backup off-site, or one that cannot be deleted from here, of every node. Apps that were left out of the copy off-site are not counted in those numbers; `apps_left_out` says how many they are. For every signed-in user |
| `PUT /drp/storages/{connection}/{storage}` | Says whether a storage is off-site and whether a server here can delete from it (administrators): `offsite` and `immutable`, both required. `connection` is the id of the Proxmox connection, `storage` the name of the storage in Proxmox. Answers 404 for a storage that is not in the list. It changes nothing on the storage |
| `GET /drp/offsite` | What goes along to the copy off-site: per app whether it goes along (`included`), per node the newest backup on a backup server here (`storage`, `backup_at`, `bytes`), whether it is encrypted (`encrypted`; `null` while Proxmox was not asked yet) or why there is none (`source`: `ok`, `none`, `files`, `offsite` or `unread`), and the size and the estimated upload time per app and in total (`bytes`, `minutes`). Also how many backups go along, how many of those are not encrypted and of how many that is not known yet (`backups`, `plain`, `encryption_unknown`). Also the guests outside the plan (`others`) and the upload speed the times are worked out with (`upload_kbit`; 0 while nobody entered one, and then every time is 0). It changes nothing. For every signed-in user |
| `PUT /drp/offsite/apps/{kind}/{id}` | Says whether an app goes along to the copy off-site (administrators): `included`, required. `kind` is `cluster` or `node`. It copies nothing and changes no backup |
| `PUT /drp/offsite/settings` | Keeps the upload speed and whether the guests outside the plan go along (administrators): `upload_kbit` in kbit/s, 0 for no speed or 100 to 100000000, and `others`, both required |
| `GET /drp/offsite/copies` | How a backup server elsewhere fetches: per storage on a backup server here that is not off-site itself the settings of its copy (`copy`, `null` while nobody set it up), how many backups go along from it (`backups`) and the name of the remote and the jobs on the server elsewhere (`name`). Also what the plan proposes (`proposal`) and the bounds (`max_keep`, `min_rate_kbit`, `max_rate_kbit`). For every signed-in user |
| `PUT /drp/offsite/copies/{connection}/{storage}` | Keeps how the server elsewhere fetches the backups of a storage (administrators): `host`, `port` (0 for 8007), `fingerprint`, `datastore`, `namespace`, `auth_id` (`user@realm!token`), `target_datastore`, `target_namespace`, `sync_at` (`HH:MM`), `keep_daily`, `keep_weekly`, `keep_monthly` (0 to 999, at least one above 0) and `rate_kbit` (0 for no limit, or 100 to 100000000). There is no field for a secret. It changes nothing on a backup server, a storage or a job |
| `DELETE /drp/offsite/copies/{connection}/{storage}` | Forgets the settings of the copy of a storage (administrators). Nothing changes on the server elsewhere |
| `GET /drp/offsite/copies/{connection}/{storage}/script` | The script for the backup server elsewhere (administrators), as `text/x-shellscript`, written from the settings and from what goes along at that moment. It holds no secret. Answers 404 while the copy is not set up, and 400 when nothing goes along |
| `GET /drp/gaps` | What is missing per app: every gap with its kind (`rpo`, `test`, `offsite` or `host`), what exactly is missing (`code`), the nodes and the hosts it holds for and the number it is about, in hours, and whether the app was left out of the copy off-site (`left_out`). Also the number of apps per kind, after how many days a restore test no longer counts, whether a storage was ticked, and what the list could not look at. It changes nothing. For every signed-in user |
| `GET /drp/scenarios/{scenario}` | Works a scenario out: what happens to every app, the VMs and containers outside the plan that fail too, what else is lost and what happens to ClusterForge itself. Also the recovery: the steps in order with their duration, the assumption that duration is (`assumption`) and the backup each node comes back from, the assumptions the recovery counts with (`assumptions`), and for every app that is hit when it is back and how much data is gone, against its targets. `scenario` is `node`, `host`, `storage`, `database`, `network`, `power`, `ransomware`, `site` or `self`; the first five ask `?target=` with the key of a part from the list. Answers 404 for a part that is no longer there and 503 when the infrastructure could not be read. It changes nothing. For every signed-in user |
| `GET /drp/assumptions` | How long the plan takes the work to last that nobody can time: per kind of work the duration that counts now (`minutes`), what the plan proposes (`default_minutes`) and whether an administrator chose it (`changed`). For every signed-in user |
| `PUT /drp/assumptions/{key}` | Chooses how long a kind of work takes (administrators): `minutes`, 1 to 525600. `key` is `ha`, `move`, `repair`, `stop`, `network`, `bridge`, `boot`, `isolate`, `hardware`, `install`, `offsite` or `self`. The number the plan proposes itself sets the assumption back to the proposal. Answers 404 for a key that does not exist |
| `DELETE /drp/assumptions/{key}` | Sets an assumption back to what the plan proposes (administrators) |

## In the event log

The event log gets a line when the importance or the targets of an app change, when an app goes back to its proposal, when the proposals are accepted, when someone changes what is said about a storage with backups, when someone changes whether an app or the guests outside the plan go along to the copy off-site, when someone changes the upload speed, when someone sets up, changes or removes the settings of the copy off-site of a storage and when someone changes an assumed duration or sets it back to the proposal, with who did it.
