# Windows monitoring agent

Windows machines do not run the ClusterForge agent. They get the lightweight **monitoring agent** (`cf-monagent`): a single program that runs as the Windows service *ClusterForge Monitoring Agent*, reads the monitoring items of its host and sends the values to ClusterForge over HTTPS. It opens no port and changes nothing on the machine.

## Adding a Windows machine

1. *Monitoring → Hosts → Add device*, give the name (and optionally the address), and tick **Windows machine with the monitoring agent**. Ping can be ticked as well.
2. ClusterForge links the template **ClusterForge Windows** and shows a PowerShell command and, separately, the key of the host. The key is shown only once.
3. On the Windows machine, open PowerShell **as administrator**, run the command and paste the key when the script asks for it:

   ```powershell
   $env:CF_MON_SERVER='https://clusterforge.example'; irm https://clusterforge.example/install/monagent.ps1 | iex
   ```

   The script downloads `cf-monagent.exe` from your ClusterForge, checks its SHA-256 and the signature of the agent manifest (see *Security*), installs it in `C:\Program Files\ClusterForge` and starts the service. Values show up under *Latest data* within a minute. Because the key is typed at the prompt, it does not end up in the PowerShell history.

For an existing host: the **Windows agent** button on the host shows when the agent last reported, its version and Windows edition, and makes a new key or revokes it. A new key stops the agent with the old one.

## What it measures

The template *ClusterForge Windows* reads:

| Key | Value |
| --- | --- |
| `windows.cpu.util` | CPU use in percent |
| `windows.cpu.num` | Number of CPUs |
| `windows.memory[total\|available\|used\|pused\|pavailable]` | Physical memory |
| `windows.uptime` | Seconds since the start |
| `windows.os` | Edition, version and build |
| `windows.fs.discovery` | Fixed drives (`{#FSNAME}`, `{#FSLABEL}`, `{#FSTYPE}`) |
| `windows.fs.size[<drive>,<total\|free\|used\|pused\|pfree>]` | Size of a drive, such as `windows.fs.size[C:,pused]` |
| `windows.service.discovery` | Services that start automatically, without trigger-start services (`{#SERVICE}`, `{#DISPLAYNAME}`) |
| `windows.service.state[<name>]` | 1 when the service runs, else 0 |
| `windows.eventlog.count[<log>,<critical\|error\|warning>,<minutes>]` | Events of that level or worse in the last minutes |

Other keys for your own items:

| Key | Value |
| --- | --- |
| `windows.process.count[<name>]` | Processes with that name, such as `sqlservr` |
| `windows.perf[<counter path>]` | A performance counter, such as `\Processor(_Total)\% Processor Time`; counter names follow the language of Windows |
| `windows.net.listen[<port>]` | 1 when a TCP port listens |
| `cf.script[<name>,<args>]` | An approved script (below) |

Problems: the agent stopped reporting (`{$MONAGENT.AGE.MAX}`, default 5 minutes), CPU, memory, drives nearly full, an automatic service that is stopped, many errors in the System log, and a recent restart. Everything else depends on *Agent meldt zich niet*, so a machine that is off raises one problem. Thresholds are macros; skip services with `{$WIN.SERVICE.IGNORE}`.

## PowerShell scripts

Custom checks are [monitoring scripts](monitoring-scripts.md) with the interpreter `powershell`. Arguments arrive through `param()` or `$args`; print one value or JSON.

```powershell
param([string]$Path = 'D:\Backup')
$newest = Get-ChildItem -LiteralPath $Path -File | Sort-Object LastWriteTime -Descending | Select-Object -First 1
[int]((Get-Date) - $newest.LastWriteTime).TotalHours
```

With the item `cf.script[backup-age,D:\Backup]` this gives the age of the newest backup in hours. Python and Node.js scripts run too when they are installed.

- The agent runs a script only when its SHA-256 matches the approved one. The content goes in on standard input and is never written to disk, so the execution policy does not apply.
- Scripts run as the account of the service, which has no administrator rights. A script that was approved with the rights of SYSTEM only runs when the agent was installed with `-account system`; the other scripts then run as LOCAL SERVICE.
- Each script runs in a job object: at most 1 GiB of memory and 32 processes, and everything it started stops at its timeout (1 to 60 seconds).
- `system.run` and remote commands do not exist.

## Security

- The key (`cfm_...`) belongs to one host. It can only fetch the items of that host and send their values; ClusterForge keeps only its SHA-256. The configuration in `%ProgramData%\ClusterForge\monagent` is readable by SYSTEM, administrators and the service only. The installer sets these rights and refuses a directory or file there that belongs to another user.
- The service runs under its own account `NT SERVICE\cf-monagent`, a member of *Event Log Readers* and *Performance Monitor Users* and nothing else. Install with `-account system` (or `$env:CF_MON_ACCOUNT='system'` before the command) only for scripts that need the rights of SYSTEM.
- The agent talks HTTPS to the address you gave; plain HTTP is refused except to localhost. For a server with a self-signed certificate, install with `-pin <sha256 of the public key>`.
- The install script checks the minisign signature of the agent manifest before it installs anything, and refuses a binary that is not in that manifest. It uses the public key of the agents of your server by default; set `$env:CF_MON_PUBKEY='RW...'` to require a specific key (the release notes list the key of each release). A server without signed agents (an own build without a signing key) gets a warning, unless `CF_MON_PUBKEY` is set: then the script refuses.
- `$env:CF_MON_FINGERPRINT='sha256//...'` makes the script trust only the server key with that pin, for the self-signed HTTPS listener of ClusterForge on port 8443 (*Settings → Agent address* shows the pin). The agent then uses the same pin.
- The script warns when `CF_MON_SERVER` is plain `http://`: the agent and the key would cross the network unprotected.
- While ClusterForge cannot be reached, the agent keeps up to 5000 values and sends them later.

## Commands

```
cf-monagent install -server https://clusterforge.example -key cfm_...   (as administrator)
cf-monagent install ... -account system    only for scripts that need the rights of SYSTEM
cf-monagent uninstall
cf-monagent run                    run in the foreground, for troubleshooting
cf-monagent check windows.fs.discovery
cf-monagent version
```

The service log is `%ProgramData%\ClusterForge\monagent\monagent.log`.
