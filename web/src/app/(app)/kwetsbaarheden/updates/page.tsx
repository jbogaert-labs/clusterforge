"use client";

import Link from "next/link";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { useRunSecUpdates, useSaveSecUpdates, useSecUpdates, type SecUpdateGroup, type SecUpdatesOverview } from "@/lib/security";
import { tr } from "@/lib/tr";

// Beveiligingsupdates (plugin): per cluster een automatische
// rolling-ronde met alleen de pakketten die een open, oplosbare CVE dichten.
// KEV-pakketten meteen, de rest in het updatevenster; Proxmox-hosts alleen
// als voorstel.

const stateLabel: Record<SecUpdateGroup["state"], string> = {
  nu: tr("p.kwetsbaarheden.updates.begint_nu"),
  klaar: tr("p.kwetsbaarheden.updates.in_het_venster"),
  wacht: tr("p.kwetsbaarheden.updates.wacht"),
  uit: tr("common.uit"),
  voorstel: tr("common.voorstel"),
};
const stateTone: Record<SecUpdateGroup["state"], "green" | "amber" | "slate" | "red"> = {
  nu: "green",
  klaar: "green",
  wacht: "amber",
  uit: "slate",
  voorstel: "amber",
};

export default function SecurityUpdatesPage() {
  const data = useSecUpdates();
  const isAdmin = useIsAdmin();
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.kwetsbaarheden.updates.beveiligingsupdates")}
        description={tr("p.kwetsbaarheden.updates.clusterforge_werkt_per_cluster_alleen")}
      />
      {data.isError && <Alert>{tr("p.kwetsbaarheden.updates.beveiligingsupdates_laden_mislukte")}</Alert>}
      {data.data && (
        <>
          <Settings ov={data.data} isAdmin={isAdmin} />
          <Groups groups={data.data.groups} isAdmin={isAdmin} />
          {data.data.proposals.length > 0 && <Proposals groups={data.data.proposals} />}
        </>
      )}
    </div>
  );
}

function Settings({ ov, isAdmin }: { ov: SecUpdatesOverview; isAdmin: boolean }) {
  const save = useSaveSecUpdates();
  const s = ov.settings;
  return (
    <Card title={tr("common.instellingen")}>
      <div className="space-y-2 text-sm">
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            checked={s.kev_now}
            disabled={!isAdmin || save.isPending}
            onChange={(e) => save.mutate({ kev_now: e.target.checked, docker_media: s.docker_media })}
          />
          {tr("p.kwetsbaarheden.updates.kev_pakketten_meteen_bijwerken_hoogstens")}</label>
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            checked={s.docker_media}
            disabled={!isAdmin || save.isPending}
            onChange={(e) => save.mutate({ kev_now: s.kev_now, docker_media: e.target.checked })}
          />
          {tr("p.kwetsbaarheden.updates.op_media_clusters_in_het")}</label>
        {save.isError && <Alert>{tr("p.kwetsbaarheden.updates.bewaren_mislukte", { v: String(save.error) })}</Alert>}
      </div>
    </Card>
  );
}

function Groups({ groups, isAdmin }: { groups: SecUpdateGroup[]; isAdmin: boolean }) {
  return (
    <Card title={tr("p.kwetsbaarheden.updates.clusters_met_beveiligingsupdates")}>
      {groups.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.kwetsbaarheden.updates.geen_open_cve_s_met")}</p>
      ) : (
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("p.kwetsbaarheden.updates.cluster_of_node")}</th>
              <th className={thClass}>{tr("common.pakketten")}</th>
              <th className={thClass}>{tr("common.stand")}</th>
              <th className={thClass}>{tr("p.kwetsbaarheden.updates.laatste_ronde")}</th>
              <th className={thClass} />
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => (
              <GroupRow key={g.key} g={g} isAdmin={isAdmin} />
            ))}
          </tbody>
        </table>
      )}
    </Card>
  );
}

function Packages({ g }: { g: SecUpdateGroup }) {
  return (
    <div className="space-y-1">
      <div>
        {tr("p.kwetsbaarheden.updates.pakketten_cve_s", { count: g.packages.length, cves: g.cves })}{g.kev_packages.length > 0 && (
          <span className="ml-2">
            <Badge tone="red">KEV: {g.kev_packages.join(", ")}</Badge>
          </span>
        )}
        {g.docker && (
          <span className="ml-2">
            <Badge tone="slate">{tr("p.kwetsbaarheden.updates.docker_images")}</Badge>
          </span>
        )}
      </div>
      {g.packages.length > 0 && <div className="text-xs text-slate-500">{g.packages.join(" ")}</div>}
    </div>
  );
}

function GroupRow({ g, isAdmin }: { g: SecUpdateGroup; isAdmin: boolean }) {
  const run = useRunSecUpdates();
  return (
    <tr>
      <td className={tdClass}>
        <div className="font-medium">{g.cluster_id ? <Link href={`/clusters/detail?id=${g.cluster_id}`}>{g.name}</Link> : g.name}</div>
        <div className="text-xs text-slate-500">{g.nodes.join(", ")}</div>
      </td>
      <td className={tdClass}>
        <Packages g={g} />
      </td>
      <td className={tdClass}>
        <Badge tone={stateTone[g.state]}>{stateLabel[g.state]}</Badge>
        {g.reason && <div className="mt-1 text-xs text-slate-500">{g.reason}</div>}
        {g.state === "klaar" && g.next_start && <div className="text-xs text-slate-500">{tr("p.kwetsbaarheden.updates.vanaf", { v: new Date(g.next_start).toLocaleString() })}</div>}
      </td>
      <td className={tdClass}>
        {g.last ? (
          <div className="text-xs">
            {ago(g.last.started_at)}
            {g.last.job_id && (
              <>
                {" "}
                · <Link href={`/taken/detail?id=${g.last.job_id}`}>{tr("common.taak")}</Link>
              </>
            )}
            {g.last.note && <div className="text-amber-700 dark:text-amber-400">{g.last.note}</div>}
          </div>
        ) : (
          <span className="text-xs text-slate-500">{tr("common.nog_geen")}</span>
        )}
      </td>
      <td className={tdClass}>
        {isAdmin && (g.state === "klaar" || g.state === "nu") && (
          <Button variant="secondary" disabled={run.isPending} onClick={() => run.mutate(g.key)}>
            {tr("p.kwetsbaarheden.updates.nu_bijwerken")}</Button>
        )}
        {run.isError && <div className="text-xs text-red-600">{String(run.error)}</div>}
      </td>
    </tr>
  );
}

function Proposals({ groups }: { groups: SecUpdateGroup[] }) {
  return (
    <Card title={tr("p.kwetsbaarheden.updates.voorstellen_voor_proxmox_hosts")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("p.kwetsbaarheden.updates.updates_en_herstarts_van_de")}{" "}<Link href="/proxmox">{tr("common.proxmox")}</Link> {" "}{tr("p.kwetsbaarheden.updates.host_updates_clusterforge_toont_alleen")}</p>
      <table className={tableClass}>
        <thead>
          <tr>
            <th className={thClass}>{tr("common.host")}</th>
            <th className={thClass}>{tr("common.pakketten")}</th>
          </tr>
        </thead>
        <tbody>
          {groups.map((g) => (
            <tr key={g.key}>
              <td className={tdClass}>{g.name}</td>
              <td className={tdClass}>
                <Packages g={g} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  );
}
