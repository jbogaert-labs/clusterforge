# Monitoring scripts (custom items)

A monitoring script measures something that no built-in item covers. You write it in ClusterForge (*Monitoring → Configuration → Scripts*), an administrator approves it, and the ClusterForge agent runs it on every node where an item uses it. The output is the item value.

## Using a script in a template

Add an item of type **agent** with the key

```
cf.script[<script name>,<argument 1>,<argument 2>,...]
```

The item's interval decides how often the script runs. Arguments arrive as `$1`, `$2`, ... in `sh` and `bash`, and in `sys.argv` (Python) or `process.argv` (Node.js). Up to 9 arguments; user macros in the key are filled in per host.

- Print **one value** for a simple item.
- Print **JSON** for several values, and read them with dependent items and a JSONPath preprocessing step.
- An exit code other than 0 makes the item unsupported, with the first line of the output as the error.

## Safety

- **Approval by hash.** A script runs only when its current content is approved. Any change to the content, the interpreter or the privilege flag takes the approval away. The agent checks the SHA-256 of what it receives against the approved hash before it runs anything.
- **Least privilege.** Scripts run as `nobody`. Tick *Run with the agent's rights* only when a script needs root (for example `smartctl`); this is shown when approving.
- **Limits.** A timeout of 1 to 60 seconds (default 10), CPU time, file size (10 MiB) and memory (1 GiB address space; Node.js gets `--max-old-space-size=256` instead). Output is cut at 64 KiB.
- **Nothing on disk.** The program is passed on stdin; no script file is written on the node.
- **Opt-out per node.** If `/etc/clusterforge/scripts.disabled` exists on a node, its agent refuses all scripts.
- Every save, approval and deletion is in the event log.

Interpreters: `sh`, `bash`, `python3` (isolated mode, `-I`), `node` and `powershell`; they must be installed on the machine. `sh` and `bash` run on Linux nodes, `powershell` on Windows machines with the [monitoring agent](monitoring-windows.md); Python and Node.js run on both. Script items need agent protocol 74 or later (*Nodes → Update agents*).

## Testing

*Test* on the scripts page runs an approved script once on a chosen node with optional arguments and shows the output and the time it took.
