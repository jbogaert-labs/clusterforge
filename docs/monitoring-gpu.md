# Graphics card monitoring

The template *ClusterForge Linux-node* watches the NVIDIA cards of a node with the ClusterForge agent. There is nothing to set up: the rule *Grafische kaarten* (graphics cards) asks the agent every hour which cards `nvidia-smi` lists, and makes the items and the rules per card. A node without a card, or without `nvidia-smi`, gets nothing.

Only NVIDIA cards: the other makes have no tool that answers all of this.

## Who measures what

A card is often shared: the Proxmox host owns it and lends it to containers. If every node that sees the card reported its temperature, one hot card would be as many alerts as there are nodes.

| Node | What it reports |
| --- | --- |
| The machine the card sits in: a Proxmox host, another server, or a VM that gets the whole card | Whether it sees the card, and its temperature, load, memory, power draw and who uses it |
| A container that borrows the card of its host | Only whether it still sees the card |

A container whose host has no agent or no `nvidia-smi` can still measure the card: the agent answers every item there too, so add the ones you want to the node yourself (the keys are below).

## What raises an alarm

| Rule | Severity | When |
| --- | --- | --- |
| *GPU 0 is niet meer zichtbaar* (no longer visible) | High on the machine the card sits in, average in a container that borrows it | The node saw the card and has not seen it for 5 minutes |
| *GPU 0: temperatuur hoog* (temperature high) | Warning | Hotter than `{$GPU.TEMP.MAX}` (85 °C) for 5 minutes; per card with a macro context, such as `{$GPU.TEMP.MAX:"0"}` |

The temperature alert shows the temperature and who uses the card.

A graphics helper that stopped is not a rule of the card: its container belongs to a Compose project, and *Compose-project ... draait niet helemaal* (does not run completely) reports it.

### A card that is gone

The alert shows what `nvidia-smi` says. The most common answers:

| Value | What it usually is |
| --- | --- |
| `Failed to initialize NVML: Driver/library version mismatch` | The driver was updated and something still runs the old version. In a container: the NVIDIA software in the container no longer matches the driver of the host, so bring it to the same version. On the host itself: the old kernel module is still loaded, and a reboot loads the new one |
| `NVIDIA-SMI has failed because it couldn't communicate with the NVIDIA driver` | The kernel module is not loaded, often after a kernel update for which the module was not built |
| `No devices were found`, `Unable to determine the device handle for GPU ...` | The driver runs and the card does not answer: it fell off the bus, or it was given to something else. The kernel log says more |
| `nvidia-smi not found` | The program itself is gone from the node |
| `nvidia-smi does not answer` | It waits in the driver for more than 8 seconds; the agent does not start a second one next to it |
| `not listed by nvidia-smi` | It lists other cards, not this one |

Whatever computes on the card, such as subtitling, upscaling or a language model, does not work meanwhile or falls back to the processor.

The problem closes with the first answer that lists the card again. Without an answer of the agent it neither opens nor closes.

Took the card out on purpose, or gave it to a VM? Close the problem by hand: it stays closed until the card was back once. Or set `{$GPU.LOST.CONTROL}` to 0 on the host, which turns the rule off there. After seven days without the card ClusterForge forgets it: its items and its problem go.

## Who uses the card

The item *GPU 0: in gebruik door* (in use by) names the programs that compute on the card, with the memory they hold on it, the largest first:

```text
CT 210 llm: ollama 5.2 GiB, docker upscaler: python3 2 GiB, hashcat
```

| A program in | Is named |
| --- | --- |
| A container of a Proxmox host | `CT <number> <name>: <program>` |
| A Docker container on the node itself | `docker <container>: <program>` |
| A systemd service | `<service>: <program>`, or once when both have the same name |
| Anything else | The program |

Programs of the same owner with the same name count as one. The list names five and counts the rest. These are the programs `nvidia-smi` lists as computing; a desktop that only draws is not among them. Only the machine the card sits in knows them: a container sees the card, not what the others run on it.

## Items for your own templates

| Key | What it gives |
| --- | --- |
| `cf.gpu.discovery` | The cards: `{#GPUID}` (the UUID of the card, or its index when the driver gives none), `{#GPU}` (the index), `{#GPUNAME}` and `{#GPUWHERE}` (`machine`, or `container` on a node that borrows the card) |
| `cf.gpu[<gpu>,visible]` | 1 while the node sees the card, else 0 |
| `cf.gpu[<gpu>,state]` | `ok`, or what `nvidia-smi` says is wrong |
| `cf.gpu[<gpu>,temperature]` | Degrees Celsius |
| `cf.gpu[<gpu>,util]` | Load in percent |
| `cf.gpu[<gpu>,memory.used]`, `cf.gpu[<gpu>,memory.total]` | Memory in use and memory of the card, in bytes |
| `cf.gpu[<gpu>,memory.pused]` | Memory in use in percent |
| `cf.gpu[<gpu>,power]` | Power the card draws, in watt |
| `cf.gpu[<gpu>,fan]` | Fan speed in percent |
| `cf.gpu[<gpu>,processes]` | How many programs compute on the card |
| `cf.gpu[<gpu>,users]` | Who they belong to, as above |

`<gpu>` is the UUID of the card (`GPU-...`), which never changes, or its index (`0`), which can change when a card is added or lost. The shipped rule uses the UUID.

A number the card does not report, such as the fan of a card without one, *does not apply*; so do the numbers of a card the node does not see, and `processes` and `users` in a container. The memory of a card has no rule: a model that fills it is how a card is used. Two jobs on the card at the same time have no rule either, because a language model often stays loaded for a while after its last question; `cf.gpu[<gpu>,processes]` is there for a rule of your own.

The items need the agent of the release that brought them. The agent runs `nvidia-smi` once per request for the cards and, on the machine the card sits in, once for the programs: about twice a minute.
