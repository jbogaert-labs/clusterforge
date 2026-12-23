"use client";

import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useQuery } from "@tanstack/react-query";
import { Fragment, Suspense, useMemo, useState } from "react";
import { Modal } from "@/components/Modal";
import {
  ProdConfirm,
  prodConfirmed,
  useProdTotp,
} from "@/components/ProdConfirm";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
  Textarea,
  cx,
} from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useClusters, useIsAdmin } from "@/lib/inventory";
import {
  actionLabel,
  containerTone,
  fetchStackLogs,
  placementLabel,
  stackHealth,
  useImportStacks,
  useReleaseStack,
  useSaveStack,
  useStack,
  useStackJob,
  useStacks,
  type Placement,
  type Stack,
  type StackAction,
  type StackContainer,
  type StackDetail,
  type StackImportResult,
  type StackOverview,
  type StackUnmanaged,
} from "@/lib/stacks";
import { tr } from "@/lib/tr";

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

export default function ContainersPage() {
  return (
    <Suspense>
      <Containers />
    </Suspense>
  );
}

function Containers() {
  const params = useSearchParams();
  const router = useRouter();
  const clusters = useClusters();
  const isAdmin = useIsAdmin();
  const list = useMemo(() => {
    const all = clusters.data ?? [];
    // Docker-clusters eerst; de rest kan ook containers hebben.
    const docker = (c: (typeof all)[number]) =>
      c.type === "docker" || (c.template_name ?? "").startsWith("docker");
    return [...all].sort(
      (a, b) =>
        Number(docker(b)) - Number(docker(a)) || a.name.localeCompare(b.name),
    );
  }, [clusters.data]);
  const clusterId = params.get("cluster") ?? list[0]?.id ?? "";
  const data = useStacks(clusterId);

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.containers.stacks")}
        description={tr("p.containers.de_compose_projecten_van_een")}
        actions={
          <Select
            aria-label={tr("common.cluster")}
            value={clusterId}
            onChange={(e) =>
              router.replace(`/containers?cluster=${e.target.value}`)
            }
            className="min-w-56"
          >
            {list.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
                {c.template_name ? ` (${c.template_name})` : ""}
              </option>
            ))}
          </Select>
        }
      />
      {clusters.data && list.length === 0 && (
        <Alert kind="info">
          {tr("p.containers.nog_geen_clusters_maak_er")}{" "}
          <Link href="/clusters" className="underline">
            {tr("common.clusters")}</Link>
          {tr("p.containers.bijvoorbeeld_met_de_template_docker")}</Alert>
      )}
      {data.isError && <Alert>{errText(data.error)}</Alert>}
      {data.isLoading && clusterId && (
        <p className="text-sm text-slate-500">
          {tr("p.containers.laden_de_agents_worden_gevraagd")}</p>
      )}
      {data.data && <ClusterView o={data.data} isAdmin={isAdmin} />}
    </div>
  );
}

type Confirm = { action: StackAction; stacks: Stack[]; nodeId?: string };

function ClusterView({ o, isAdmin }: { o: StackOverview; isAdmin: boolean }) {
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  const [edit, setEdit] = useState<string | null>(null);
  const [logs, setLogs] = useState<{
    nodeId: string;
    hostname: string;
    container: string;
  } | null>(null);
  const [open, setOpen] = useState<Record<string, boolean>>({});
  const [msg, setMsg] = useState<{
    ok: boolean;
    text: string;
    job?: string;
  } | null>(null);
  const release = useReleaseStack(o.cluster.id);
  const nodeName = (id: string) =>
    o.nodes.find((n) => n.id === id)?.hostname ?? id.slice(0, 8);
  const outdated = o.stacks.some((s) =>
    s.nodes.some((n) => n.revision < s.revision),
  );

  return (
    <div className="space-y-6">
      {!o.available && (
        <Alert>
          {tr("p.containers.er_is_geen_masterkey_cf")}</Alert>
      )}
      {msg && (
        <Alert kind={msg.ok ? "success" : "error"}>
          {msg.text}{" "}
          {msg.job && (
            <Link
              href={`/taken/detail?id=${msg.job}`}
              className="font-medium underline"
            >
              {tr("common.taak_volgen")}</Link>
          )}
        </Alert>
      )}
      {o.job_id && (
        <Alert kind="info">
          {tr("p.containers.er_loopt_een_taak_voor")}{" "}
          <Link
            href={`/taken/detail?id=${o.job_id}`}
            className="font-medium underline"
          >
            {tr("common.bekijken_2")}</Link>
        </Alert>
      )}

      <Card title={tr("common.nodes")}>
        <div className="flex flex-wrap gap-2">
          {o.nodes.map((n) => (
            <div
              key={n.id}
              className="rounded-md border border-slate-200 px-3 py-2 text-sm dark:border-slate-800"
            >
              <div className="flex items-center gap-2 font-medium">
                <Link
                  href={`/nodes/detail?id=${n.id}`}
                  className="hover:underline"
                >
                  {n.hostname}
                </Link>
                {n.holds_vip && <Badge tone="blue">VIP</Badge>}
              </div>
              <div className="mt-1 flex flex-wrap gap-1">
                {!n.online ? (
                  <Badge tone="red">{tr("p.containers.agent_offline")}</Badge>
                ) : !n.supported ? (
                  <Badge tone="amber">{tr("p.containers.agent_te_oud", { protocol: n.protocol })}</Badge>
                ) : n.docker ? (
                  <Badge tone="green">{tr("common.docker")}</Badge>
                ) : (
                  <Badge tone="red">{tr("p.containers.geen_docker")}</Badge>
                )}
              </div>
              {n.error && (
                <p className="mt-1 max-w-64 text-xs text-red-600 dark:text-red-400">
                  {n.error}
                </p>
              )}
            </div>
          ))}
        </div>
        <p className="mt-3 text-sm text-slate-500">
          {o.cluster.vip ? (
            <>
              VIP <span className="font-mono">{o.cluster.vip}</span>
              {o.cluster.vip_owner
                ? ` op ${nodeName(o.cluster.vip_owner)}`
                : tr("p.containers.niemand_heeft_het_nu")}
              .
            </>
          ) : (
            tr("p.containers.dit_cluster_heeft_geen_vip")
          )}{" "}
          {o.nodes.some((n) => n.online && !n.supported) &&
            tr("p.containers.een_agent_die_te_oud")}
        </p>
      </Card>

      <Card
        title={
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>{tr("p.containers.beheerde_stacks", { count: o.stacks.length })}</span>
            {isAdmin && o.stacks.length > 0 && (
              <div className="flex gap-2">
                <Button
                  variant="secondary"
                  onClick={() => setConfirm({ action: "lists", stacks: [] })}
                >
                  {tr("p.containers.lijsten_en_syncs_vernieuwen")}</Button>
                <Button
                  variant={outdated ? "primary" : "secondary"}
                  onClick={() =>
                    setConfirm({ action: "apply", stacks: o.stacks })
                  }
                >
                  {tr("p.containers.alles_toepassen")}</Button>
              </div>
            )}
          </div>
        }
      >
        {o.stacks.length === 0 ? (
          <p className="text-sm text-slate-500">
            {tr("p.containers.nog_geen_beheerde_stacks_neem")}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.stack")}</th>
                  {o.nodes.map((n) => (
                    <th key={n.id} className={thClass}>
                      {n.hostname}
                      {n.holds_vip && " (VIP)"}
                    </th>
                  ))}
                  {isAdmin && <th className={thClass}>{tr("common.acties")}</th>}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {o.stacks.map((s) => (
                  <Fragment key={s.id}>
                    <tr>
                      <td className={tdClass}>
                        <button
                          className="text-left font-medium hover:underline"
                          onClick={() =>
                            setOpen({ ...open, [s.id]: !open[s.id] })
                          }
                        >
                          {open[s.id] ? "▾" : "▸"} {s.name}
                        </button>
                        <div className="font-mono text-xs text-slate-500">
                          {s.dir}
                        </div>
                        <div className="mt-1 flex flex-wrap gap-1">
                          <Badge
                            tone={s.placement === "vip" ? "blue" : "slate"}
                          >
                            {placementLabel[s.placement]}
                          </Badge>
                          {s.critical && <Badge tone="amber">{tr("p.containers.kritiek")}</Badge>}
                          {s.desired === "stopped" && <Badge>{tr("common.gestopt_2")}</Badge>}
                          {s.sync_paths.length > 0 && s.placement === "vip" && (
                            <Badge>{tr("p.containers.sync", { sync_schedule: s.sync_schedule })}</Badge>
                          )}
                          <Badge>{tr("p.containers.rev", { revision: s.revision })}</Badge>
                        </div>
                      </td>
                      {o.nodes.map((n) => {
                        const sn = s.nodes.find((x) => x.node_id === n.id);
                        if (!sn)
                          return (
                            <td
                              key={n.id}
                              className={cx(tdClass, "text-slate-500 dark:text-slate-400")}
                            >
                              –
                            </td>
                          );
                        const h = stackHealth(sn, s.desired);
                        return (
                          <td key={n.id} className={tdClass}>
                            <Badge tone={h.tone}>{h.text}</Badge>
                            {sn.revision < s.revision && (
                              <div className="mt-1 text-xs text-amber-700 dark:text-amber-300">
                                {sn.revision === 0
                                  ? tr("p.containers.nog_niet_toegepast")
                                  : tr("p.containers.rev_nieuw", { revision: sn.revision, revision2: s.revision })}
                              </div>
                            )}
                            {sn.error && (
                              <div
                                className="mt-1 max-w-56 text-xs text-red-600 dark:text-red-400"
                                title={sn.error}
                              >
                                {sn.error.length > 120
                                  ? sn.error.slice(0, 120) + "…"
                                  : sn.error}
                              </div>
                            )}
                            {sn.applied_at && (
                              <div className="mt-1 text-xs text-slate-500">
                                {tr("p.containers.toegepast", { ago: ago(sn.applied_at) })}</div>
                            )}
                          </td>
                        );
                      })}
                      {isAdmin && (
                        <td className={tdClass}>
                          <div className="flex flex-wrap gap-1">
                            <Button
                              variant="secondary"
                              className="px-2 py-1"
                              onClick={() =>
                                setConfirm({ action: "apply", stacks: [s] })
                              }
                            >
                              {tr("common.toepassen")}</Button>
                            {s.desired === "running" ? (
                              <Button
                                variant="secondary"
                                className="px-2 py-1"
                                onClick={() =>
                                  setConfirm({ action: "stop", stacks: [s] })
                                }
                              >
                                {tr("common.stoppen")}</Button>
                            ) : (
                              <Button
                                variant="secondary"
                                className="px-2 py-1"
                                onClick={() =>
                                  setConfirm({ action: "start", stacks: [s] })
                                }
                              >
                                {tr("common.starten")}</Button>
                            )}
                            <Button
                              variant="secondary"
                              className="px-2 py-1"
                              onClick={() =>
                                setConfirm({ action: "restart", stacks: [s] })
                              }
                            >
                              {tr("common.herstarten")}</Button>
                            <Button
                              variant="secondary"
                              className="px-2 py-1"
                              onClick={() =>
                                setConfirm({ action: "update", stacks: [s] })
                              }
                            >
                              {tr("common.bijwerken")}</Button>
                            <Button
                              variant="ghost"
                              className="px-2 py-1"
                              onClick={() => setEdit(s.id)}
                            >
                              {tr("common.bewerken")}</Button>
                          </div>
                        </td>
                      )}
                    </tr>
                    {open[s.id] && (
                      <tr>
                        <td
                          colSpan={o.nodes.length + (isAdmin ? 2 : 1)}
                          className="bg-slate-50/60 px-3 py-3 dark:bg-slate-900/40"
                        >
                          <StackContainers
                            s={s}
                            nodeName={nodeName}
                            onLogs={
                              isAdmin
                                ? (nodeId, container) =>
                                    setLogs({
                                      nodeId,
                                      hostname: nodeName(nodeId),
                                      container,
                                    })
                                : undefined
                            }
                          />
                          {isAdmin && (
                            <div className="mt-3 flex flex-wrap gap-2">
                              <Button
                                variant="secondary-danger"
                                onClick={() =>
                                  setConfirm({ action: "down", stacks: [s] })
                                }
                              >
                                {tr("p.containers.containers_verwijderen_down")}</Button>
                              <Button
                                variant="ghost"
                                disabled={release.isPending}
                                onClick={async () => {
                                  if (
                                    !await askConfirm(
                                      tr("p.containers.loslaten_de_containers_en_bestanden", { name: s.name }),
                                    )
                                  )
                                    return;
                                  release.mutate(s.id, {
                                    onSuccess: (r) =>
                                      setMsg({
                                        ok: true,
                                        text: tr("p.containers.losgelaten_de_containers_blijven_draaien", { name: s.name }),
                                        job: r.job_id ?? undefined,
                                      }),
                                    onError: (e) =>
                                      setMsg({ ok: false, text: errText(e) }),
                                  });
                                }}
                              >
                                {tr("p.containers.loslaten")}</Button>
                            </div>
                          )}
                          {s.notes && (
                            <p className="mt-2 text-sm whitespace-pre-wrap text-slate-600 dark:text-slate-300">
                              {s.notes}
                            </p>
                          )}
                        </td>
                      </tr>
                    )}
                  </Fragment>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {isAdmin && <ImportCard o={o} onDone={setMsg} />}
      {o.others.length > 0 && <OthersCard o={o} />}

      {confirm && (
        <ConfirmJob
          o={o}
          c={confirm}
          onClose={() => setConfirm(null)}
          onDone={setMsg}
        />
      )}
      {edit && (
        <EditStack
          o={o}
          id={edit}
          onClose={() => setEdit(null)}
          onApply={(s) => setConfirm({ action: "apply", stacks: [s] })}
        />
      )}
      {logs && (
        <LogsModal
          clusterId={o.cluster.id}
          {...logs}
          onClose={() => setLogs(null)}
        />
      )}
    </div>
  );
}

function ContainerRow({
  c,
  onLogs,
}: {
  c: StackContainer;
  onLogs?: () => void;
}) {
  return (
    <tr>
      <td className={tdClass}>
        <span className="font-medium">{c.service || c.name}</span>
        <div className="font-mono text-xs text-slate-500">{c.image}</div>
      </td>
      <td className={tdClass}>
        <Badge tone={containerTone(c)}>
          {c.state}
          {c.health ? ` · ${c.health}` : ""}
        </Badge>
        <div className="text-xs text-slate-500">{c.status}</div>
        {(c.restarts ?? 0) > 0 && (
          <div className="text-xs text-amber-700 dark:text-amber-300">
            {c.restarts}{tr("p.containers.herstart")}</div>
        )}
      </td>
      <td className={cx(tdClass, "font-mono text-xs")}>
        {(c.ports ?? []).join(", ") || "–"}
      </td>
      <td className={tdClass}>
        {onLogs && (
          <Button variant="ghost" className="px-2 py-1" onClick={onLogs}>
            {tr("common.logs")}</Button>
        )}
      </td>
    </tr>
  );
}

function StackContainers({
  s,
  nodeName,
  onLogs,
}: {
  s: Stack;
  nodeName: (id: string) => string;
  onLogs?: (nodeId: string, c: string) => void;
}) {
  return (
    <div className="space-y-3">
      {s.nodes.map((n) => (
        <div key={n.node_id}>
          <div className="text-sm font-medium">
            {nodeName(n.node_id)}{" "}
            {n.should ? (
              ""
            ) : (
              <span className="text-slate-500">
                {tr("p.containers.hoort_hier_niet_te_draaien")}</span>
            )}
          </div>
          {n.containers.length === 0 ? (
            <p className="text-sm text-slate-500">{tr("p.containers.geen_containers")}</p>
          ) : (
            <table className={tableClass}>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {n.containers.map((c) => (
                  <ContainerRow
                    key={c.id}
                    c={c}
                    onLogs={
                      onLogs ? () => onLogs(n.node_id, c.name) : undefined
                    }
                  />
                ))}
              </tbody>
            </table>
          )}
        </div>
      ))}
    </div>
  );
}

function ConfirmJob({
  o,
  c,
  onClose,
  onDone,
}: {
  o: StackOverview;
  c: Confirm;
  onClose: () => void;
  onDone: (m: { ok: boolean; text: string; job?: string }) => void;
}) {
  const job = useStackJob(o.cluster.id);
  const [typed, setTyped] = useState("");
  const totp = useProdTotp();
  const prod = o.cluster.environment === "prod" && c.action !== "lists";
  const names = c.stacks.map((s) => s.name).join(", ") || tr("p.containers.alle_stacks");
  const explain: Record<StackAction, string> = {
    apply:
      tr("p.containers.zet_de_bestanden_op_de"),
    start: tr("p.containers.zet_de_gewenste_stand_op"),
    stop: tr("p.containers.zet_de_gewenste_stand_op_2"),
    restart: tr("p.containers.herstart_de_containers_waar_de"),
    update:
      tr("p.containers.haalt_de_nieuwste_images_docker"),
    down: tr("p.containers.verwijdert_de_containers_en_netwerken"),
    lists:
      tr("p.containers.schrijft_de_lijst_voor_keepalived"),
  };
  const ok = !prod || prodConfirmed(o.cluster.slug, typed, totp);
  return (
    <Modal title={`${actionLabel[c.action]}: ${names}`} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        <p>{explain[c.action]}</p>
        {prod && (
          <ProdConfirm
            slug={o.cluster.slug}
            value={typed}
            onChange={setTyped}
          />
        )}
        {job.isError && <Alert>{errText(job.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            variant={c.action === "down" ? "danger" : "primary"}
            disabled={!ok || job.isPending}
            onClick={() =>
              job.mutate(
                {
                  action: c.action,
                  stack_ids: c.stacks.length
                    ? c.stacks.map((s) => s.id)
                    : undefined,
                  node_id: c.nodeId,
                  confirm: prod ? typed : undefined,
                },
                {
                  onSuccess: (r) => {
                    onDone({
                      ok: true,
                      text: tr("p.containers.gestart_voor", { v: actionLabel[c.action], names }),
                      job: r.job_id,
                    });
                    onClose();
                  },
                },
              )
            }
          >
            {actionLabel[c.action]}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

type ImportChoice = {
  on: boolean;
  source: string;
  placement: Placement;
  critical: boolean;
  sync: string;
};

function ImportCard({
  o,
  onDone,
}: {
  o: StackOverview;
  onDone: (m: { ok: boolean; text: string }) => void;
}) {
  const imp = useImportStacks(o.cluster.id);
  const multi = o.cluster.vip !== "" && o.nodes.length > 1;
  // Per projectnaam: op welke nodes het staat.
  const groups = useMemo(() => {
    const m = new Map<string, StackUnmanaged[]>();
    for (const u of o.unmanaged)
      m.set(u.project.name, [...(m.get(u.project.name) ?? []), u]);
    return [...m.entries()].sort((a, b) => a[0].localeCompare(b[0]));
  }, [o.unmanaged]);
  const [overrides, setOverrides] = useState<Record<string, ImportChoice>>({});
  const [results, setResults] = useState<StackImportResult[]>([]);
  const choice = useMemo(() => {
    const out: Record<string, ImportChoice> = {};
    for (const [name, us] of groups) {
      // De bron is de node met het VIP, anders de eerste waar het draait.
      const src =
        us.find((u) => u.node_id === o.cluster.vip_owner) ??
        us.find((u) => u.containers.some((c) => c.state === "running")) ??
        us[0];
      out[name] = overrides[name] ?? {
        on: false,
        source: src.node_id,
        placement:
          us.length === 1 && o.nodes.length > 1 && !multi
            ? "node"
            : multi
              ? "vip"
              : "alle",
        critical: false,
        sync: src.sync_paths.join("\n"),
      };
    }
    return out;
  }, [groups, overrides, o.cluster.vip_owner, o.nodes.length, multi]);
  const setChoice = setOverrides;

  if (groups.length === 0) {
    return (
      <Card title={tr("common.overnemen")}>
        <p className="text-sm text-slate-500">
          {tr("p.containers.er_draaien_geen_compose_projecten")}</p>
        {results.length > 0 && <ImportResults results={results} />}
      </Card>
    );
  }
  const set = (name: string, p: Partial<ImportChoice>) =>
    setChoice({ ...choice, [name]: { ...choice[name], ...p } });
  const chosen = Object.entries(choice).filter(([, c]) => c.on);
  const run = async () => {
    const bySource = new Map<string, [string, ImportChoice][]>();
    for (const e of chosen)
      bySource.set(e[1].source, [...(bySource.get(e[1].source) ?? []), e]);
    const all: StackImportResult[] = [];
    try {
      for (const [source, items] of bySource) {
        const r = await imp.mutateAsync({
          node_id: source,
          items: items.map(([name, c]) => ({
            name,
            placement: c.placement,
            node_ids: c.placement === "node" ? [c.source] : undefined,
            critical: c.critical,
            sync_paths:
              c.placement === "vip"
                ? c.sync
                    .split("\n")
                    .map((x) => x.trim())
                    .filter(Boolean)
                : [],
          })),
        });
        all.push(...r);
      }
      setResults(all);
      const bad = all.filter((r) => r.error).length;
      onDone({
        ok: bad === 0,
        text: bad
          ? tr("p.containers.overgenomen_mislukt_zie_overnemen", { v: all.length - bad, bad })
          : tr("p.containers.overgenomen_er_veranderde_nog_niets", { count: all.length }),
      });
    } catch (e) {
      onDone({ ok: false, text: errText(e) });
    }
  };

  return (
    <Card title={tr("p.containers.overnemen_projecten", { count: groups.length })}>
      <div className="space-y-3 text-sm">
        <p className="text-slate-600 dark:text-slate-300">
          {tr("p.containers.deze_compose_projecten_draaien_al")}{multi &&
            tr("p.containers.met_plaatsing_vip_draait_de")}
        </p>
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}></th>
                <th className={thClass}>{tr("p.containers.project")}</th>
                <th className={thClass}>{tr("common.bron")}</th>
                <th className={thClass}>{tr("p.containers.plaatsing")}</th>
                <th className={thClass}>{tr("common.kritiek")}</th>
                <th className={thClass}>{tr("p.containers.sync_mappen_bij_vip")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {groups.map(([name, us]) => {
                const c = choice[name];
                if (!c) return null;
                const src = us.find((u) => u.node_id === c.source) ?? us[0];
                const bad = src.containers.filter(
                  (x) => containerTone(x) === "red",
                ).length;
                return (
                  <tr key={name}>
                    <td className={tdClass}>
                      <input
                        type="checkbox"
                        aria-label={tr("common.f.overnemen", { name })}
                        checked={c.on}
                        onChange={(e) => set(name, { on: e.target.checked })}
                      />
                    </td>
                    <td className={tdClass}>
                      <div className="font-medium">{name}</div>
                      <div className="font-mono text-xs text-slate-500">
                        {src.project.working_dir}
                      </div>
                      <div className="text-xs text-slate-500">
                        {tr("p.containers.containers_op", { count: src.containers.length })}{" "}
                        {us.map((u) => u.hostname).join(", ")}
                        {bad > 0 && (
                          <span className="text-red-600 dark:text-red-400">
                            {" "}
                            {tr("p.containers.kapot", { bad })}</span>
                        )}
                      </div>
                      {(src.project.missing ?? []).length > 0 && (
                        <div className="text-xs text-red-600 dark:text-red-400">
                          {tr("p.containers.ontbreekt", { missing: (src.project.missing ?? []).join(", ") })}</div>
                      )}
                    </td>
                    <td className={tdClass}>
                      <Select
                        aria-label={tr("common.bron")}
                        value={c.source}
                        onChange={(e) =>
                          set(name, {
                            source: e.target.value,
                            sync: (
                              us.find((u) => u.node_id === e.target.value)
                                ?.sync_paths ?? []
                            ).join("\n"),
                          })
                        }
                      >
                        {us.map((u) => (
                          <option key={u.node_id} value={u.node_id}>
                            {u.hostname}
                            {u.node_id === o.cluster.vip_owner ? " (VIP)" : ""}
                          </option>
                        ))}
                      </Select>
                    </td>
                    <td className={tdClass}>
                      <Select
                        aria-label={tr("p.containers.plaatsing")}
                        value={c.placement}
                        onChange={(e) =>
                          set(name, { placement: e.target.value as Placement })
                        }
                      >
                        {(["vip", "alle", "node"] as Placement[]).map((p) => (
                          <option key={p} value={p}>
                            {p === "node"
                              ? tr("p.containers.alleen_de_bronnode")
                              : placementLabel[p]}
                          </option>
                        ))}
                      </Select>
                    </td>
                    <td className={tdClass}>
                      <input
                        type="checkbox"
                        aria-label={`${name} kritiek`}
                        checked={c.critical}
                        onChange={(e) =>
                          set(name, { critical: e.target.checked })
                        }
                      />
                    </td>
                    <td className={tdClass}>
                      {c.placement === "vip" ? (
                        <Textarea
                          rows={Math.max(2, c.sync.split("\n").length)}
                          className="min-w-64 font-mono text-xs"
                          value={c.sync}
                          onChange={(e) => set(name, { sync: e.target.value })}
                        />
                      ) : (
                        <span className="text-xs text-slate-500">
                          {tr("p.containers.geen_sync")}</span>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
        <div className="flex items-center gap-2">
          <Button
            disabled={chosen.length === 0 || imp.isPending || !o.available}
            onClick={run}
          >
            {imp.isPending ? tr("p.containers.overnemen") : tr("common.f.n_overnemen", { count: chosen.length })}
          </Button>
          <Button
            variant="ghost"
            onClick={() =>
              setChoice(
                Object.fromEntries(
                  Object.entries(choice).map(([k, v]) => [
                    k,
                    { ...v, on: true },
                  ]),
                ),
              )
            }
          >
            {tr("p.containers.alles_aanvinken")}</Button>
        </div>
        {results.length > 0 && <ImportResults results={results} />}
      </div>
    </Card>
  );
}

function ImportResults({ results }: { results: StackImportResult[] }) {
  return (
    <ul className="space-y-1 text-sm">
      {results.map((r) => (
        <li key={r.name}>
          <span className="font-medium">{r.name}</span>:{" "}
          {r.error ? (
            <span className="text-red-600 dark:text-red-400">{r.error}</span>
          ) : (
            <>
              {tr("p.containers.bestanden", { count: r.files.length, files: r.files.join(", ") })}{r.skipped.length > 0 && (
                <span className="text-slate-500">
                  {" "}
                  {tr("p.containers.niet_meegenomen", { skipped: r.skipped.join(", ") })}</span>
              )}
            </>
          )}
        </li>
      ))}
    </ul>
  );
}

function OthersCard({ o }: { o: StackOverview }) {
  return (
    <Card title={tr("p.containers.containers_zonder_compose_project")}>
      <p className="mb-2 text-sm text-slate-500">
        {tr("p.containers.deze_containers_zijn_met_docker")}</p>
      <table className={tableClass}>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {o.others.flatMap((u) =>
            u.containers.map((c) => (
              <tr key={u.node_id + c.id}>
                <td className={tdClass}>{u.hostname}</td>
                <td className={tdClass}>{c.name}</td>
                <td className={cx(tdClass, "font-mono text-xs")}>{c.image}</td>
                <td className={tdClass}>
                  <Badge tone={containerTone(c)}>{c.state}</Badge>
                </td>
              </tr>
            )),
          )}
        </tbody>
      </table>
    </Card>
  );
}

function EditStack({
  o,
  id,
  onClose,
  onApply,
}: {
  o: StackOverview;
  id: string;
  onClose: () => void;
  onApply: (s: Stack) => void;
}) {
  const d = useStack(id);
  return (
    <Modal
      title={d.data ? tr("p.containers.bewerken", { name: d.data.stack.name }) : tr("common.stack")}
      onClose={onClose}
      wide
    >
      {d.isError && <Alert>{errText(d.error)}</Alert>}
      {d.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
      {d.data && (
        <EditForm
          key={d.data.stack.revision}
          o={o}
          d={d.data}
          onClose={onClose}
          onApply={onApply}
        />
      )}
    </Modal>
  );
}

function EditForm({
  o,
  d,
  onClose,
  onApply,
}: {
  o: StackOverview;
  d: StackDetail;
  onClose: () => void;
  onApply: (s: Stack) => void;
}) {
  const save = useSaveStack(o.cluster.id);
  const s = d.stack;
  const id = s.id;
  const [files, setFiles] = useState(() =>
    d.files.map((f) => ({ path: f.path, content: f.content, mode: f.mode })),
  );
  const [tab, setTab] = useState(0);
  const [form, setForm] = useState(() => ({
    placement: s.placement,
    node_ids: s.node_ids,
    critical: s.critical,
    desired: s.desired,
    compose: s.compose_files.join(", "),
    sync: s.sync_paths.join("\n"),
    schedule: s.sync_schedule,
    notes: s.notes,
    note: "",
  }));
  const [saved, setSaved] = useState<Stack | null>(null);
  const [newPath, setNewPath] = useState("");

  return (
    <div className="space-y-4 text-sm">
      {saved ? (
        <div className="space-y-3">
          <Alert kind="success">
            {tr("p.containers.bewaard_als_revisie_er_veranderde", { revision: saved.revision })}</Alert>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={onClose}>
              {tr("p.containers.later")}</Button>
            <Button
              onClick={() => {
                onClose();
                onApply(saved);
              }}
            >
              {tr("p.containers.nu_toepassen")}</Button>
          </div>
        </div>
      ) : (
        <>
          <p className="text-slate-500">
            {tr("p.containers.wachtwoorden_staan_als_geheim_n")}</p>
          <div className="flex flex-wrap gap-1 border-b border-slate-200 dark:border-slate-800">
            {files.map((f, i) => (
              <button
                key={f.path + i}
                onClick={() => setTab(i)}
                className={cx(
                  "-mb-px border-b-2 px-2 py-1 font-mono text-xs",
                  tab === i
                    ? "border-brand-600"
                    : "border-transparent text-slate-500",
                )}
              >
                {f.path}
              </button>
            ))}
          </div>
          {files[tab] && (
            <div className="space-y-2">
              <Textarea
                rows={18}
                spellCheck={false}
                className="w-full font-mono text-xs"
                value={files[tab].content}
                onChange={(e) =>
                  setFiles(
                    files.map((f, i) =>
                      i === tab ? { ...f, content: e.target.value } : f,
                    ),
                  )
                }
              />
              <Button
                variant="ghost"
                className="px-2 py-1"
                onClick={() => {
                  setFiles(files.filter((_, i) => i !== tab));
                  setTab(0);
                }}
              >
                {tr("p.containers.uit_de_stack_halen", { path: files[tab].path })}</Button>
            </div>
          )}
          <div className="flex gap-2">
            <Input
              placeholder={tr("p.containers.nieuw_bestand_bv_config_app")}
              className="font-mono text-xs"
              value={newPath}
              onChange={(e) => setNewPath(e.target.value.trim())}
            />
            <Button
              variant="secondary"
              disabled={!newPath || files.some((f) => f.path === newPath)}
              onClick={() => {
                setFiles([
                  ...files,
                  { path: newPath, content: "", mode: 0o644 },
                ]);
                setTab(files.length);
                setNewPath("");
              }}
            >
              {tr("common.toevoegen")}</Button>
          </div>

          <div className="grid gap-3 md:grid-cols-2">
            <Field label={tr("p.containers.plaatsing")} htmlFor="st-placement">
              <Select
                id="st-placement"
                value={form.placement}
                onChange={(e) =>
                  setForm({ ...form, placement: e.target.value as Placement })
                }
              >
                {(["vip", "alle", "node"] as Placement[]).map((p) => (
                  <option key={p} value={p}>
                    {placementLabel[p]}
                  </option>
                ))}
              </Select>
            </Field>
            <Field
              label={tr("p.containers.compose_bestanden")}
              htmlFor="st-compose"
              hint={tr("p.containers.in_volgorde_met_komma_s")}
            >
              <Input
                id="st-compose"
                className="font-mono text-xs"
                value={form.compose}
                onChange={(e) => setForm({ ...form, compose: e.target.value })}
              />
            </Field>
          </div>
          {form.placement === "node" && (
            <div className="flex flex-wrap gap-3">
              {o.nodes.map((n) => (
                <label key={n.id} className="flex items-center gap-1">
                  <input
                    type="checkbox"
                    checked={form.node_ids.includes(n.id)}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        node_ids: e.target.checked
                          ? [...form.node_ids, n.id]
                          : form.node_ids.filter((x) => x !== n.id),
                      })
                    }
                  />
                  {n.hostname}
                </label>
              ))}
            </div>
          )}
          <div className="flex flex-wrap gap-4">
            <label className="flex items-center gap-1">
              <input
                type="checkbox"
                checked={form.critical}
                onChange={(e) =>
                  setForm({ ...form, critical: e.target.checked })
                }
              />
              {tr("p.containers.kritiek_het_vip_gaat_weg")}</label>
            <label className="flex items-center gap-1">
              <input
                type="checkbox"
                checked={form.desired === "running"}
                onChange={(e) =>
                  setForm({
                    ...form,
                    desired: e.target.checked ? "running" : "stopped",
                  })
                }
              />
              {tr("p.containers.hoort_te_draaien")}</label>
          </div>
          {form.placement === "vip" && (
            <div className="grid gap-3 md:grid-cols-2">
              <Field
                label={tr("p.containers.sync_mappen")}
                htmlFor="st-sync"
                hint={tr("p.containers.een_per_regel_van_de")}
              >
                <Textarea
                  id="st-sync"
                  rows={4}
                  className="font-mono text-xs"
                  value={form.sync}
                  onChange={(e) => setForm({ ...form, sync: e.target.value })}
                />
              </Field>
              <Field label={tr("p.containers.sync_schema_cron")} htmlFor="st-sched">
                <Input
                  id="st-sched"
                  className="font-mono text-xs"
                  value={form.schedule}
                  onChange={(e) =>
                    setForm({ ...form, schedule: e.target.value })
                  }
                />
              </Field>
            </div>
          )}
          <Field label={tr("p.containers.notities")} htmlFor="st-notes">
            <Textarea
              id="st-notes"
              rows={2}
              value={form.notes}
              onChange={(e) => setForm({ ...form, notes: e.target.value })}
            />
          </Field>
          <Field label={tr("p.containers.wat_veranderde_er_bij_de")} htmlFor="st-note">
            <Input
              id="st-note"
              value={form.note}
              onChange={(e) => setForm({ ...form, note: e.target.value })}
            />
          </Field>
          {save.isError && <Alert>{errText(save.error)}</Alert>}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={onClose}>
              {tr("common.annuleren")}</Button>
            <Button
              disabled={save.isPending}
              onClick={() =>
                save.mutate(
                  {
                    id,
                    body: {
                      files,
                      compose_files: form.compose
                        .split(",")
                        .map((x) => x.trim())
                        .filter(Boolean),
                      placement: form.placement,
                      node_ids: form.placement === "node" ? form.node_ids : [],
                      critical: form.critical,
                      desired: form.desired,
                      sync_paths: form.sync
                        .split("\n")
                        .map((x) => x.trim())
                        .filter(Boolean),
                      sync_schedule: form.schedule,
                      notes: form.notes,
                      note: form.note,
                    },
                  },
                  { onSuccess: setSaved },
                )
              }
            >
              {tr("common.bewaren_2")}</Button>
          </div>
          {d.revisions.length > 0 && (
            <details>
              <summary className="cursor-pointer text-slate-500">
                {tr("p.containers.revisies", { count: d.revisions.length })}</summary>
              <ul className="mt-2 space-y-1">
                {d.revisions.map((r) => (
                  <li key={r.revision}>
                    {tr("p.containers.rev_2", { revision: r.revision, ago: ago(r.created_at) })}{" "}
                    {r.username || tr("common.systeem")}
                    {r.note && ` · ${r.note}`}
                  </li>
                ))}
              </ul>
            </details>
          )}
        </>
      )}
    </div>
  );
}

function LogsModal({
  clusterId,
  nodeId,
  hostname,
  container,
  onClose,
}: {
  clusterId: string;
  nodeId: string;
  hostname: string;
  container: string;
  onClose: () => void;
}) {
  const [tail, setTail] = useState(300);
  const q = useQuery({
    queryKey: ["stack-logs", clusterId, nodeId, container, tail],
    queryFn: () => fetchStackLogs(clusterId, nodeId, container, tail),
    retry: false,
  });
  const text = q.data ?? null;
  const err = q.isError ? errText(q.error) : "";
  return (
    <Modal
      title={tr("p.containers.logs_van_op", { container, hostname })}
      onClose={onClose}
      wide
    >
      <div className="space-y-2">
        <div className="flex items-center gap-2 text-sm">
          <span>{tr("p.containers.laatste")}</span>
          <Select
            aria-label={tr("p.containers.aantal_regels")}
            value={tail}
            onChange={(e) => setTail(Number(e.target.value))}
          >
            {[100, 300, 1000, 3000].map((n) => (
              <option key={n} value={n}>
                {tr("p.containers.regels", { n })}</option>
            ))}
          </Select>
          <Link
            className="ml-auto text-brand-600 hover:underline"
            href={`/logs?node=${nodeId}&kind=docker&name=${encodeURIComponent(container)}&cluster=1`}
          >
            {tr("p.containers.filteren_en_vergelijken_met_de")}</Link>
        </div>
        {err && <Alert>{err}</Alert>}
        {text === null && !err ? (
          <p className="text-sm text-slate-500">{tr("common.laden")}</p>
        ) : (
          <pre className="max-h-[60vh] overflow-auto rounded bg-slate-950 p-3 text-xs whitespace-pre-wrap text-slate-100">
            {text || tr("p.logs.leeg")}
          </pre>
        )}
      </div>
    </Modal>
  );
}
