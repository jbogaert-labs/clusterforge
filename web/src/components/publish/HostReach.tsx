"use client";

import { Alert, Badge, Button } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useReachPublishHost, type PublishHost } from "@/lib/publish";
import { tr } from "@/lib/tr";

// HostReach: which connection the app needs from every NPM node, tested
// from each of them. After a failover another node proxies, so a firewall
// rule for one node (or only the shared address) is not enough.
export function HostReach({ host }: { host: PublishHost }) {
  const reach = useReachPublishHost();
  if (!host.forward_host || !host.forward_port) return null;
  const r = reach.data;
  const failed = r?.nodes.filter((n) => !n.ok && !n.skipped) ?? [];
  return (
    <div className="space-y-2 rounded border border-slate-200 p-3 dark:border-slate-800">
      <p className="text-sm font-medium">{tr("c.publish.hostreach.titel")}</p>
      <p className="text-xs text-slate-500">
        {tr("c.publish.hostreach.uitleg", { host: host.forward_host, port: host.forward_port })}
      </p>
      <Button variant="secondary" disabled={reach.isPending} onClick={() => reach.mutate(host.id)}>
        {reach.isPending ? tr("common.bezig_3") : tr("c.publish.hostreach.testen")}
      </Button>
      {reach.isError && <Alert>{reach.error instanceof ApiError ? reach.error.message : tr("common.er_ging_iets_mis")}</Alert>}
      {r && (
        <>
          <ul className="space-y-1 text-sm">
            {r.nodes.map((n) => (
              <li key={n.node} className="flex flex-wrap items-center gap-2">
                {n.skipped ? (
                  <Badge>{tr("c.publish.hostreach.niet_getest")}</Badge>
                ) : n.ok ? (
                  <Badge tone="green">{tr("c.publish.hostreach.bereikbaar")}</Badge>
                ) : (
                  <Badge tone="red">{tr("c.publish.hostreach.onbereikbaar")}</Badge>
                )}
                <span className="font-medium break-all">{n.node}</span>
                {n.address && <span className="text-xs text-slate-500">{n.address}</span>}
                {n.active && <span className="text-xs text-slate-500">{tr("c.publish.hostreach.actief")}</span>}
                {(n.error || n.skipped) && (
                  <span className="block w-full text-xs break-words text-slate-500">{n.error || n.skipped}</span>
                )}
              </li>
            ))}
          </ul>
          {failed.length > 0 && (
            <Alert>
              {tr("c.publish.hostreach.open_zetten", {
                from: failed.map((n) => n.address || n.node).join(", "),
                host: r.host,
                port: r.port,
              })}
            </Alert>
          )}
        </>
      )}
    </div>
  );
}
