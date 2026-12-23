"use client";

import { useState } from "react";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionModal } from "@/components/publish/ActionModal";
import { Alert, Badge, Button, Card } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useCrowdSecEdge, useSetCrowdSecEdge, type CrowdSecEdgeNode } from "@/lib/crowdsec";
import { usePublishOverview } from "@/lib/publish";
import { fmtLocale, tr } from "@/lib/tr";

const num = new Intl.NumberFormat(fmtLocale());

// Blocking by real visitor address behind a CDN. The firewall bouncer on an
// NPM node only sees the addresses of the CDN; here ClusterForge writes the
// active bans to a file on every NPM node and nginx answers 403 by the real
// visitor address. Per proxy host and off by default, so it can be tried on
// one host first; one button turns everything off at once.

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

function stateBadge(n: CrowdSecEdgeNode) {
  switch (n.state) {
    case "ok":
      return <Badge tone="green">{tr("c.crowdsec.edge.state_ok")}</Badge>;
    case "waiting":
      return <Badge tone="blue">{tr("c.crowdsec.edge.state_waiting")}</Badge>;
    case "skip":
      return <Badge>{tr("c.crowdsec.edge.state_skip")}</Badge>;
    case "off":
      return <Badge>{tr("c.crowdsec.edge.state_off")}</Badge>;
    case "offline":
      return <Badge tone="amber">{tr("c.crowdsec.edge.state_offline")}</Badge>;
    case "agent_update":
      return <Badge tone="amber">{tr("c.crowdsec.edge.state_agent_update")}</Badge>;
    case "error":
      return <Badge tone="red">{tr("c.crowdsec.edge.state_error")}</Badge>;
    default:
      return <Badge>{tr("c.crowdsec.edge.state_pending")}</Badge>;
  }
}

function reasonText(r?: string) {
  switch (r) {
    case "no_npm":
      return tr("c.crowdsec.edge.reason_no_npm");
    case "agent_update":
      return tr("c.crowdsec.edge.reason_agent_update");
    case "not_ready":
      return tr("c.crowdsec.edge.reason_not_ready");
    default:
      return "";
  }
}

export function EdgeBlock({ isAdmin }: { isAdmin: boolean }) {
  const q = useCrowdSecEdge();
  const set = useSetCrowdSecEdge();
  const pub = usePublishOverview();
  const [bulk, setBulk] = useState<"on" | "off" | null>(null);
  const [confirmOff, setConfirmOff] = useState(false);
  const e = q.data;
  const hosts = pub.data?.hosts ?? [];
  const blocking = hosts.filter((h) => h.edge_block).length;

  return (
    <Card title={tr("c.crowdsec.edge.titel")}>
      <div className="max-w-3xl space-y-3 text-sm">
        <p className="text-slate-600 dark:text-slate-400">{tr("c.crowdsec.edge.uitleg")}</p>
        <p className="text-xs text-slate-500">{tr("c.crowdsec.edge.nooit")}</p>
        {q.isError && <Alert>{errText(q.error)}</Alert>}
        {e && (
          <>
            {!e.enabled && (
              <div className="flex flex-wrap items-center gap-2">
                <Badge>{tr("c.crowdsec.edge.uit")}</Badge>
                {isAdmin && (
                  <Button disabled={set.isPending} onClick={() => set.mutate(true)}>
                    {tr("c.crowdsec.edge.aanzetten")}
                  </Button>
                )}
              </div>
            )}
            {e.enabled && (
              <div className="space-y-2">
                <div className="flex flex-wrap items-center gap-2">
                  {e.ready ? (
                    <Badge tone="green">{tr("c.crowdsec.edge.klaar")}</Badge>
                  ) : (
                    <Badge tone="amber">{tr("c.crowdsec.edge.niet_klaar")}</Badge>
                  )}
                  {pub.data && (
                    <span className="text-slate-600 dark:text-slate-400">
                      {tr("c.crowdsec.edge.hosts_blokkeren", { n: blocking, count: hosts.length })}
                    </span>
                  )}
                </div>
                {!e.ready && reasonText(e.reason) && <Alert kind="info">{reasonText(e.reason)}</Alert>}
                {isAdmin && (
                  <div className="flex flex-wrap gap-2">
                    {e.ready && pub.data && blocking < hosts.length && (
                      <Button variant="secondary" onClick={() => setBulk("on")}>
                        {tr("c.crowdsec.edge.alle_publicaties_aan")}
                      </Button>
                    )}
                    {pub.data && blocking > 0 && (
                      <Button variant="secondary" onClick={() => setBulk("off")}>
                        {tr("c.crowdsec.edge.alle_publicaties_uit")}
                      </Button>
                    )}
                    {!confirmOff ? (
                      <Button variant="secondary-danger" disabled={set.isPending} onClick={() => setConfirmOff(true)}>
                        {tr("c.crowdsec.edge.alles_uit")}
                      </Button>
                    ) : (
                      <span className="flex flex-wrap items-center gap-2">
                        <span>{tr("c.crowdsec.edge.alles_uit_zeker")}</span>
                        <Button
                          variant="danger"
                          disabled={set.isPending}
                          onClick={() => set.mutate(false, { onSettled: () => setConfirmOff(false) })}
                        >
                          {tr("c.crowdsec.edge.ja_alles_uit")}
                        </Button>
                        <Button variant="secondary" onClick={() => setConfirmOff(false)}>
                          {tr("common.annuleren")}
                        </Button>
                      </span>
                    )}
                  </div>
                )}
                <p className="text-xs text-slate-500">{tr("c.crowdsec.edge.per_host")}</p>
              </div>
            )}
            {set.isError && <Alert>{errText(set.error)}</Alert>}
            {e.nodes.length > 0 && (
              <>
                {/* Phones: one block per node; wider screens: a table. */}
                <ul className="space-y-2 sm:hidden">
                  {e.nodes.map((n) => (
                    <li key={n.node_id} className="rounded border border-slate-200 p-3 dark:border-slate-800">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="font-medium break-all">{n.hostname}</span>
                        {stateBadge(n)}
                      </div>
                      <dl className="mt-2 grid grid-cols-2 gap-x-3 gap-y-1 text-xs">
                        <dt className="text-slate-500">{tr("c.crowdsec.edge.eigen")}</dt>
                        <dd>{num.format(n.own)}</dd>
                        <dt className="text-slate-500">{tr("c.crowdsec.edge.lijsten")}</dt>
                        <dd>{num.format(n.lists)}</dd>
                        <dt className="text-slate-500">{tr("c.crowdsec.edge.geweigerd")}</dt>
                        <dd>{num.format(n.dropped)}</dd>
                        <dt className="text-slate-500">{tr("c.crowdsec.edge.geschreven")}</dt>
                        <dd>{n.written_at ? ago(n.written_at) : "–"}</dd>
                      </dl>
                      {n.detail && <p className="mt-2 text-xs break-words text-slate-500">{n.detail}</p>}
                    </li>
                  ))}
                </ul>
                <div className="hidden overflow-x-auto sm:block">
                  <table className={tableClass}>
                    <thead>
                      <tr>
                        <th className={thClass}>{tr("c.crowdsec.edge.npm_node")}</th>
                        <th className={thClass}>{tr("c.crowdsec.edge.status")}</th>
                        <th className={thClass}>{tr("c.crowdsec.edge.eigen")}</th>
                        <th className={thClass}>{tr("c.crowdsec.edge.lijsten")}</th>
                        <th className={thClass} title={tr("c.crowdsec.edge.geweigerd_uitleg")}>
                          {tr("c.crowdsec.edge.geweigerd")}
                        </th>
                        <th className={thClass}>{tr("c.crowdsec.edge.geschreven")}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {e.nodes.map((n) => (
                        <tr key={n.node_id}>
                          <td className={tdClass}>
                            <span className="font-medium">{n.hostname}</span>
                            {n.detail && <span className="block text-xs text-slate-500">{n.detail}</span>}
                          </td>
                          <td className={tdClass}>{stateBadge(n)}</td>
                          <td className={tdClass}>{num.format(n.own)}</td>
                          <td className={tdClass}>{num.format(n.lists)}</td>
                          <td className={tdClass}>{num.format(n.dropped)}</td>
                          <td className={tdClass}>{n.written_at ? ago(n.written_at) : "–"}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                <p className="text-xs text-slate-500">{tr("c.crowdsec.edge.geweigerd_uitleg")}</p>
              </>
            )}
            {e.nodes.length === 0 && <p className="text-xs text-slate-500">{tr("c.crowdsec.edge.geen_npm")}</p>}
          </>
        )}
      </div>
      {bulk && (
        <ActionModal
          title={bulk === "on" ? tr("c.crowdsec.edge.alle_publicaties_aan") : tr("c.crowdsec.edge.alle_publicaties_uit")}
          action={{ action: "edge_block", on: bulk === "on" }}
          onClose={() => setBulk(null)}
        />
      )}
    </Card>
  );
}
