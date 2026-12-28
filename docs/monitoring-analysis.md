# Data analysis

*Monitoring → Data → Analysis* looks through the stored values for what a fixed threshold misses. It is read-only, computed on request, and limited to the hosts the user may see.

## Anomalies

Every numeric item in the chosen period is compared with what that item usually does at the same moment:

- with at least 3 weeks of data: the same hour of the week,
- with at least 3 days: the same hour of the day,
- otherwise: the whole period.

The difference is expressed in robust standard deviations (σ, based on the median absolute deviation, so earlier spikes do not hide new ones). A run of unusual values is shown once, at its strongest point. *Sensitivity* sets the bar: high 3σ, normal 4σ, low 6σ.

Periods and resolution: last day (5-minute points), 7 days and 30 days (hourly), 90 days (3-hourly). Periods longer than 7 days read the hourly trends when they are available.

## Forecasts

A straight line (least squares) is fitted through each item. It is listed when it fits well (R² at least 0.6) and either:

- reaches a natural limit within the look-ahead: 100 for a rising percentage, 0 for a falling percentage or byte count; or
- moves at least 20% over the look-ahead.

Items that hit their limit soonest come first.

## Correlation

*Correlation* on an anomaly or forecast compares how that item changes with how every other item changes (on the same host or on all hosts), with up to three steps of lag either way. Changes are compared rather than levels, so two series that both just grow do not look related. A positive lag means the other item follows. The strongest 30 with |r| ≥ 0.6 are shown.

*Problems together* lists pairs of problems that opened within a few minutes of each other at least three times in the period, when at least half of the openings of the first came with the second. Numbers in problem names are ignored, so "CPU 91%" and "CPU 95%" count as the same problem. Such pairs are good candidates for a trigger dependency.

## In triggers

These functions work on the values the engine keeps in memory (the last 24 hours):

| Function | Value |
| --- | --- |
| `forecast(/host/key,period,time)` | The value expected `time` from now, from a straight line through `period` |
| `timeleft(/host/key,period,limit)` | Seconds until that line reaches `limit`; `-1` when it is not heading there |
| `timeleft(/host/key,period,limit,"steady")` | The same, but only for a value that moved towards `limit` during the whole `period`; `-1` otherwise |
| `anomaly(/host/key,period)` | How many robust standard deviations the last value is from the others in `period` |

`period` is a time (`6h`) or a number of values (`#30`). Examples:

```
timeleft(/Linux/vfs.fs.size[/,pused],6h,100)>=0 and timeleft(/Linux/vfs.fs.size[/,pused],6h,100)<1d
anomaly(/Linux/system.cpu.util,2h)>6
```

A straight line through one large file predicts a full disk that never comes. The fit `"steady"` splits the period in three equal parts and only counts the value when each part brought at least a tenth of the whole movement: a disk that keeps filling, not a burst. It needs a period in time, and it is unknown until the history of the item covers that period, so a rule never guesses from a few values. After a restart the server reads the numeric values its rules look back on from VictoriaMetrics; without a metrics store a rule waits until the server has run for the period. The shipped disk rules use it, see [Disk space](monitoring-disks.md).

## What a problem shows

A problem shows the last value of the first item of its expression. Two functions change what a rule shows and when it speaks, without deciding anything themselves:

| Function | Value |
| --- | --- |
| `info(/host/key)` | Always true. The problem shows the last value of this item, in its units, instead of the first item |
| `info(value,"s")` | Always true. The problem shows `value`, the result of any expression, in the given units |
| `hasdata(/host/key,period)` | `1` when the item gave a value within `period`, `0` when it did not or when the host has no such item; never unknown |

Several `info()` calls are shown in order, separated by `; `. Seconds are written as a duration (`2h 44m`), bytes and bits per second are scaled, and a `timeleft()` that is not heading to its limit is left out. An alert then reads like `Last value: 2h 44m; 96.2 %`:

```
timeleft(/Linux/vfs.fs.size[/,pused],30m,100,"steady")<6h
  and info(timeleft(/Linux/vfs.fs.size[/,pused],30m,100,"steady"),"s")
  and info(/Linux/vfs.fs.size[/,pused])
```

`hasdata()` lets one rule stand in for another whose source fell silent. The storage rules of Proxmox use it to leave the alert to the rule of the storage pool for as long as the agent reports that pool: `... and hasdata(/Proxmox/cf.pool[tank,pused],10m)=0`.

## API

- `POST /api/v1/monitor/analysis` — anomalies and forecasts (`range`, `host_ids`, `tag`, `value`, `key`, `sensitivity`, `horizon_days`).
- `POST /api/v1/monitor/analysis/correlate` — related items for `host_id` and `key` (`range`, `within`, `min`).
- `GET /api/v1/monitor/analysis/related-problems?range=30d&window=5` — problems that open together.
