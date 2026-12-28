# Container monitoring

ClusterForge watches the Docker containers of a node at two levels.

- **Per node, always.** The template *ClusterForge Linux-node* counts what is wrong on the node and raises the alarm. There is nothing to set up.
- **Per container, when you ask for it.** The template *ClusterForge Docker-containers* gives every container its own values, with their history, and four rules that only show.

## What the node reports

| Rule | Severity | When |
| --- | --- | --- |
| *Container is niet gezond* (container is not healthy) | Average | A container runs while its own health check has been failing for 5 minutes |
| *Container blijft herstarten* (container keeps restarting) | Average | Docker has been starting a container again for 3 minutes, or started containers again `{$DOCKER.RESTARTS.MAX}` (3) times in a quarter of an hour |
| *Compose-project ... draait niet helemaal* (does not run completely) | Average | A Compose project has not been running completely for 5 minutes |
| *Proces gestopt wegens geheugentekort (OOM)* (process stopped because memory ran out) | Average | The kernel stopped a process in the last hour, on the node or in a container with a limit of its own |
| *Docker antwoordt niet* (Docker does not answer) | Average | Docker is installed and has not listed its containers for 3 minutes |
| *Versie van Docker gewijzigd* (version of Docker changed) | Information | Docker has another version than at the measurement before; see [Limits and changes on a node](monitoring-templates.md#limits-and-changes-on-a-node) |

The first two name the containers in the alert, and how often each one started again:

```text
db, web (4×)
```

While Docker does not answer, nothing says how the containers of the node are doing: the checks of the agent about Docker fail, and a failed check gives no value a rule can read. *Docker antwoordt niet* is the rule that says so, and the rules about the Compose projects of the node wait behind it, so one problem shows instead of one per project. The rule does not apply on a node without Docker, on one that only has the client of Docker, nor where Docker is switched off on purpose: its service is disabled or masked.

## Follow every container

The template *ClusterForge Docker-containers* comes with ClusterForge and is linked to nothing: one node can run dozens of containers, and every container adds five or six items. On *Monitoring → Templates*, open the template and choose **Link**: one host, a cluster, a role or a kind of node. [Monitoring templates](monitoring-templates.md) describes the choices.

- On a node without Docker the template finds nothing, so it is safe to link it to a whole kind of node.
- The agent of the node has to know the items. Until it is updated, the rule says on the host that it asks for a newer agent, and makes nothing.
- The rule looks for containers every ten minutes.

### Which containers

A container is followed by the name Docker gives it, the stopped ones too. A container that is made anew under the same name, as `docker compose` does after an update, keeps its items and its history.

Containers that get another name every time are skipped: `docker run --rm`, `docker compose run`, and the tasks of a Swarm service.

To leave out more, set the macro `{$CONTAINER.IGNORE}` on the host or the template to a regular expression on the name, such as `^(tmp-|buildx_)`.

A container that is removed keeps its items for a day. After that they go, together with a problem that was still open.

### The values per container

| Item | Value |
| --- | --- |
| *toestand* (state) | What the container does: `running`, `running (healthy)`, `running (unhealthy)`, `restarting`, `paused`, `created`, or `exited (137)` with the exit code |
| *image* | The image as it was asked for and its short id: `nginx:1.27 (0f5c1a9d3b7e)`. The history shows when a tag such as `latest` moved on |
| *gezondheidscontrole faalt* (health check fails) | 1 while the container runs and its health check fails. Only for a container that has a health check |
| *automatische herstarts* (automatic restarts) | How often Docker started the container again since the previous reading |
| *proces gestopt wegens geheugentekort* (process stopped because memory ran out) | 1 while Docker says the kernel stopped a process of the container |
| *leeftijd van het image* (age of the image) | The time since the image was built |

### The rules per container

All four are informational: the problem is in the list on the host with a start and an end, and no alert goes out. The rules of the node above send the alert, so nothing alerts twice.

| Rule | When | The problem shows |
| --- | --- | --- |
| *Container web: niet gezond* (not healthy) | The health check has been failing for 5 minutes | `running (unhealthy)` |
| *Container web: blijft herstarten* (keeps restarting) | Docker started the container again `{$CONTAINER.RESTARTS.MAX}` (3) times in a quarter of an hour | `restarting` |
| *Container web: proces gestopt wegens geheugentekort (OOM)* | Docker says the kernel stopped a process of the container because memory ran out | `exited (137)` |
| *Container web: image ouder dan de termijn* (image older than the term) | The image was built more than `{$CONTAINER.IMAGE.AGE.MAX}` (365 days) ago | `nginx:1.19 (0f5c1a9d3b7e); 402d` |

A container that may restart more often, or whose image may be older, gets a value of its own with its name as context: `{$CONTAINER.RESTARTS.MAX:"web"}` = `10`, `{$CONTAINER.IMAGE.AGE.MAX:"registry"}` = `0`.

### What Docker says about memory

What the memory flag of Docker means depends on its version.

| Docker | The value is 1 |
| --- | --- |
| 24 and later | From the moment the kernel stops any process in the container until the container starts again. Also when only a helper process was stopped and the container runs on |
| Up to 23 | When the container stopped for lack of memory the last time it stopped. It stays while the container runs again |

A container that Docker starts again at once clears the flag on Docker 24 and later, often before the agent reads it. That kill is not lost: the restart counts for the container, and *Proces gestopt wegens geheugentekort (OOM)* on the node reports every kill the kernel logs.

### The age of an image

The age counts from the day the image was built by its maker, not from the day you pulled it. An image that is a year old gets no updates any more, or the container was not updated in all that time.

The item does not apply, and the rule stays silent, when the image does not say when it was built (some build tools leave the date out), or when the image was removed from the node while its container still exists.

## Macros

| Macro | Default | Meaning |
| --- | --- | --- |
| `{$DOCKER.RESTARTS.MAX}` | 3 | On *ClusterForge Linux-node*: restarts of all containers of the node in a quarter of an hour |
| `{$CONTAINER.IGNORE}` | `^$` | Containers the discovery skips, as a regular expression on the name; none by default |
| `{$CONTAINER.RESTARTS.MAX}` | 3 | Restarts of one container in a quarter of an hour; per container with its name as context |
| `{$CONTAINER.IMAGE.AGE.MAX}` | 365d | Time since the image was built; per container with its name as context; `0` turns the rule off |

## Items for your own templates

| Key | Value |
| --- | --- |
| `cf.docker.health[unhealthy]`, `cf.docker.health[unhealthy.list]` | How many running containers have a failing health check, and their names |
| `cf.docker.health[restarting]`, `cf.docker.health[restarting.list]` | How many containers Docker is starting again, and the names of those and of the ones that started again in the last quarter, with how often |
| `cf.docker.health[restarts]` | Automatic restarts of all containers, counted since they were made |
| `cf.docker.answers` | 1 when Docker lists its containers, 0 when it is installed and does not. *Does not apply* on a node without Docker or with only its client, or where its service is disabled or masked. Asks for an agent of this version |
| `cf.docker.version` | The version of Docker, from what the agent reports about the node. *Does not apply* without Docker |
| `cf.docker.container.discovery` | The containers: `{#CONTAINER}` (the name), `{#IMAGE}` (the image as it was asked for), `{#PROJECT}` (the Compose project, or empty) and `{#HEALTHCHECK}` (1 with a health check, else 0) |
| `cf.docker.container[<name>,state]` | What the container does, as above |
| `cf.docker.container[<name>,image]` | The image and its short id |
| `cf.docker.container[<name>,unhealthy]` | 1 while it runs and its health check fails; does not apply without a health check |
| `cf.docker.container[<name>,restarts]` | Automatic restarts since the container was made. Docker starts the count again at 0 for a container that is made anew, so keep it as the change, with the preprocessing step `SIMPLE_CHANGE` |
| `cf.docker.container[<name>,oom]` | 1 while Docker says the kernel stopped a process of it for lack of memory |
| `cf.docker.container[<name>,image.age]` | Seconds since its image was built |

A rule of your own on the state can say that one container has to run. This one, on the host, is a problem as soon as `db` does not run:

```text
find(/<host>/cf.docker.container[db,state],,"like","running")=0
```
