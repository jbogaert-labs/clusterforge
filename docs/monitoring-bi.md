# Monitoring data in Power BI and Excel

ClusterForge Monitoring offers its data as a read-only **OData v4 feed**. Power BI, Excel and most other BI tools read it with their built-in OData connector, without a custom connector or gateway. The plugin **ClusterForge Monitoring** must be on.

## Address and token

- Feed address: `https://<your ClusterForge>/api/v1/monitor/odata/`
- Create a token under **Settings → API tokens** with the purpose **Monitoring data for BI**, scope `monitor.bi`. The token can only read this feed.
- In Power BI Desktop: **Get data → OData feed**, paste the address, choose **Basic**, enter any user name and the token as the password. Excel: **Data → Get Data → From Other Sources → From OData Feed**, the same way. For scheduled refresh in the Power BI service, use the same Basic credentials.
- Other clients can send the token as `Authorization: Bearer <token>`.

## Tables

| Table | Rows | Default range |
| --- | --- | --- |
| `Hosts` | Every monitored host with its kind, mode, cluster, tags and templates. | all |
| `Items` | Every item of every host with its name, units and last value (`NumericValue` when it is a number). | all |
| `Problems` | Problems with severity, open and resolve time, duration in seconds, acknowledgement and tags. | opened in the last 90 days, plus all open ones |
| `HourlyTrends` | Min, average and max per item per hour. | last 7 days, at most 93 days |
| `DailyTrends` | Min, average and max per item per day. | last 90 days, at most 2 years |

`Time` in the trend tables is the start of the hour or day, in UTC. To keep the data flow small there is no table with every raw value: use the trends, and narrow them with a filter.

## Query options

- `$filter` with `eq`, `ne`, `gt`, `ge`, `lt`, `le`, `and`, `or`, `not`, parentheses and the functions `contains`, `startswith`, `endswith`, `tolower`, `toupper`, `trim`, `length`, `year`, `month`, `day`, `hour` and `minute`.
- `$select`, `$orderby`, `$top`, `$skip`, `$count=true`, and `/$count` after a table name.
- A filter on `Time` (trends) or `OpenedAt` (problems) sets the range that is read; a filter on `HostId` or `Key` reads only those hosts or items. Example: `HourlyTrends?$filter=Key eq 'system.cpu.util' and Time ge 2026-12-01T00:00:00Z`.
- A response holds at most 5,000 rows; the rest follows through `@odata.nextLink`, which Power BI and Excel follow by themselves. A client can ask for smaller pages with `Prefer: odata.maxpagesize=<n>`. A query that would give more than 1,000,000 rows is refused: narrow it with a filter.
- Options the feed does not support (such as `$expand` or arithmetic in a filter) answer `501 Not Implemented`.
