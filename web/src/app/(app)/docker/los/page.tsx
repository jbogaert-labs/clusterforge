"use client";

import { useDockerRun } from "@/components/docker/common";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import { cpath, useDockerHosts, type DockerCall, type DockerHost, type DockerStray } from "@/lib/docker";
import { useIsAdmin } from "@/lib/inventory";
import { tr } from "@/lib/tr";

// Losse containers naast ClusterForge (plugin losse-containers, 7/12): op
// een node van een cluster uit een template, containers die niet van
// ClusterForge zijn (cf-…, clusterforge of een beheerde stack). Opruimen
// stopt en verwijdert ze, alleen na bevestiging; nooit vanzelf.
function callsFor(strays: DockerStray[]): DockerCall[] {
  const calls: DockerCall[] = [];
  for (const s of strays) {
    if (s.state === "running" || s.state === "restarting" || s.state === "paused") {
      calls.push({ method: "POST", path: cpath(s.name, "/stop"), ignore_missing: true });
    }
    calls.push({ method: "DELETE", path: cpath(s.name), ignore_missing: true });
  }
  return calls;
}

export default function Page() {
  const isAdmin = useIsAdmin();
  const hostsQ = useDockerHosts();
  const { run, modal } = useDockerRun();
  const hosts = (hostsQ.data?.hosts ?? []).filter((h) => (h.summary?.strays ?? []).length > 0);
  const watched = (hostsQ.data?.hosts ?? []).filter((h) => h.template === "media-platform").length;

  function cleanup(h: DockerHost, strays: DockerStray[], title: string) {
    const names = strays.map((s) => s.name).join(", ");
    void run(h.node_id, h.hostname, callsFor(strays), {
      title,
      what: (
        <>
          {tr("common.op_2")}{" "}<b>{h.hostname}</b> {" "}{tr("p.docker.los.stoppen_als_ze_draaien_en")}{" "}<span className="font-mono break-all">{names}</span>{tr("p.docker.los.hun_images_en_volumes_blijven")}</>
      ),
    });
  }

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("p.docker.los.losse_containers")}
        description={tr("p.docker.los.containers_op_de_nodes_van")}
      />
      {hostsQ.isError && <Alert>{tr("p.docker.los.docker_nodes_lezen_mislukt")}</Alert>}
      {hostsQ.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
      {!hostsQ.isLoading && hosts.length === 0 && (
        <Alert kind="success">{tr("p.docker.los.geen_losse_containers_op_de", { watched })}</Alert>
      )}
      {hosts.map((h) => {
        const strays = h.summary?.strays ?? [];
        const dubbel = strays.filter((s) => s.duplicate);
        return (
          <Card
            key={h.node_id}
            title={
              <span className="flex flex-wrap items-center gap-2">
                {h.hostname}
                {h.cluster && <span className="text-sm font-normal text-slate-500">{h.cluster}</span>}
                {dubbel.length > 0 && <Badge tone="amber">{tr("p.docker.los.dubbel", { count: dubbel.length })}</Badge>}
              </span>
            }
          >
            <div className="space-y-3">
              <table className="w-full text-sm">
                <thead className="text-left text-xs text-slate-500">
                  <tr>
                    <th className="py-1 pr-3 font-medium">{tr("common.container")}</th>
                    <th className="py-1 pr-3 font-medium">{tr("p.docker.los.project")}</th>
                    <th className="py-1 pr-3 font-medium">{tr("common.image")}</th>
                    <th className="py-1 pr-3 font-medium">{tr("common.stand")}</th>
                    <th className="py-1" />
                  </tr>
                </thead>
                <tbody>
                  {strays.map((s) => (
                    <tr key={s.id} className="border-t border-slate-100 dark:border-slate-800">
                      <td className="py-1.5 pr-3 font-mono break-all">
                        {s.name}
                        {s.duplicate && (
                          <span className="ml-2">
                            <Badge tone="amber">{tr("p.docker.los.dubbel_naast", { duplicate: s.duplicate })}</Badge>
                          </span>
                        )}
                      </td>
                      <td className="py-1.5 pr-3 font-mono text-xs">{s.project || "—"}</td>
                      <td className="py-1.5 pr-3 font-mono text-xs break-all">{s.image}</td>
                      <td className="py-1.5 pr-3 text-xs">
                        <Badge tone={s.state === "running" ? (s.duplicate ? "amber" : "blue") : "slate"}>{s.state}</Badge>{" "}
                        <span className="text-slate-500">{s.status}</span>
                      </td>
                      <td className="py-1.5 text-right">
                        {isAdmin && (
                          <Button variant="secondary-danger" onClick={() => cleanup(h, [s], tr("p.docker.los.opruimen_op", { name: s.name, hostname: h.hostname }))}>
                            {tr("common.opruimen")}</Button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {isAdmin && strays.length > 1 && (
                <div className="flex flex-wrap justify-end gap-2">
                  {dubbel.length > 0 && dubbel.length < strays.length && (
                    <Button variant="secondary-danger" onClick={() => cleanup(h, dubbel, tr("p.docker.los.dubbele_containers_opruimen_op", { hostname: h.hostname }))}>
                      {tr("p.docker.los.alleen_de_dubbele_opruimen", { count: dubbel.length })}</Button>
                  )}
                  <Button variant="danger" onClick={() => cleanup(h, strays, tr("p.docker.los.losse_containers_opruimen_op", { hostname: h.hostname }))}>
                    {tr("p.docker.los.alles_opruimen", { count: strays.length })}</Button>
                </div>
              )}
            </div>
          </Card>
        );
      })}
      {modal}
    </div>
  );
}
