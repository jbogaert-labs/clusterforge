"use client";

import Link from "next/link";
import { useMemo, useState } from "react";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import { useClusters, useIsAdmin } from "@/lib/inventory";
import {
  baselineKindLabel,
  fixStatusLabel,
  fixTone,
  useBaseline,
  useHardening,
  useSaveBaseline,
  type BaselineMode,
  type BaselineNode,
  type BaselineProfile,
} from "@/lib/security";
import { tr, fmtLocale } from "@/lib/tr";

// Verharding-baseline (plugin): de veilige regels uit
// Verharding standaard op elke node, ook op nieuwe, zonder per node aan te
// vinken. ClusterForge herstelt drift; SSH met terugdraaitimer en een
// automatische controle in plaats van bevestigen.

const modes: { key: BaselineMode; label: string; help: string }[] = [
  {
    key: "auto",
    label: tr("p.kwetsbaarheden.baseline.automatisch"),
    help: tr("p.kwetsbaarheden.baseline.clusterforge_zet_het_goed_en"),
  },
  {
    key: "voorstel",
    label: tr("p.kwetsbaarheden.baseline.alleen_voorstel"),
    help: tr("p.kwetsbaarheden.baseline.toont_wat_er_zou_veranderen"),
  },
  { key: "uit", label: tr("common.uit_2"), help: tr("p.kwetsbaarheden.baseline.geen_baseline") },
];
const modeTone: Record<BaselineMode, "green" | "amber" | "slate"> = {
  auto: "green",
  voorstel: "amber",
  uit: "slate",
};

const parts: {
  key: "sysctl" | "files" | "ssh" | "services";
  label: string;
  help: string;
}[] = [
  {
    key: "sysctl",
    label: tr("p.kwetsbaarheden.baseline.kernel_en_netwerk_sysctl"),
    help: tr("p.kwetsbaarheden.baseline.redirects_source_routing_rp_filter"),
  },
  {
    key: "files",
    label: tr("p.kwetsbaarheden.baseline.bestandsrechten"),
    help: tr("p.kwetsbaarheden.baseline.etc_shadow_gshadow_passwd_sshd"),
  },
  {
    key: "ssh",
    label: "SSH",
    help: tr("p.kwetsbaarheden.baseline.root_alleen_met_sleutel_moderne"),
  },
  {
    key: "services",
    label: tr("common.diensten"),
    help: tr("p.kwetsbaarheden.baseline.telnet_rsh_uit_fail2ban_uit"),
  },
];

export default function BaselinePage() {
  const data = useBaseline();
  const isAdmin = useIsAdmin();
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.kwetsbaarheden.baseline.verharding_baseline")}
        description={tr("p.kwetsbaarheden.baseline.de_veilige_regels_uit_verharding")}
      />
      {data.isError && <Alert>{tr("p.kwetsbaarheden.baseline.baseline_laden_mislukte")}</Alert>}
      {data.data && (
        <>
          <Summary nodes={data.data.nodes} />
          <Profiles profiles={data.data.profiles} isAdmin={isAdmin} />
          <Nodes nodes={data.data.nodes} />
        </>
      )}
    </div>
  );
}

function Summary({ nodes }: { nodes: BaselineNode[] }) {
  const auto = nodes.filter((n) => n.mode === "auto" && !n.note);
  const ok = auto.filter((n) => n.pending.length === 0 && n.held.length === 0).length;
  const held = nodes.filter((n) => n.held.length > 0).length;
  const proposals = nodes.filter((n) => n.mode === "voorstel" && n.pending.length > 0).length;
  const blocked = nodes.filter((n) => n.note && n.kind !== "appliance" && n.mode !== "uit").length;
  return (
    <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
      <Tile label={tr("p.kwetsbaarheden.baseline.volgens_baseline")} value={`${ok}/${auto.length}`} tone={ok === auto.length ? "green" : "amber"} />
      <Tile label={tr("p.kwetsbaarheden.baseline.met_fout_oorzaak_hieronder")} value={held} tone={held > 0 ? "red" : undefined} />
      <Tile label={tr("p.kwetsbaarheden.baseline.voorstellen")} value={proposals} tone={proposals > 0 ? "amber" : undefined} />
      <Tile label={tr("p.kwetsbaarheden.baseline.kan_niet_offline_oude_agent")} value={blocked} tone={blocked > 0 ? "amber" : undefined} />
    </div>
  );
}

function Tile({ label, value, tone }: { label: string; value: string | number; tone?: "red" | "amber" | "green" }) {
  const color = tone === "red" ? "text-red-600" : tone === "amber" ? "text-amber-700 dark:text-amber-400" : tone === "green" ? "text-green-700 dark:text-green-400" : "";
  return (
    <div className="rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
      <div className="text-xs font-medium uppercase tracking-wide text-slate-500">{label}</div>
      <div className={`mt-1 text-2xl font-semibold ${color}`}>{value}</div>
    </div>
  );
}

function Profiles({ profiles, isAdmin }: { profiles: BaselineProfile[]; isAdmin: boolean }) {
  const clusters = useClusters().data ?? [];
  const [adding, setAdding] = useState("");
  const have = new Set(profiles.map((p) => p.cluster_id).filter(Boolean));
  const free = clusters.filter((c) => !have.has(c.id));
  return (
    <Card title={tr("common.profielen")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("p.kwetsbaarheden.baseline.een_profiel_per_soort_node")}</p>
      <div className="space-y-3">
        {profiles.map((p) => (
          <ProfileRow key={p.scope} p={p} isAdmin={isAdmin} />
        ))}
      </div>
      {isAdmin && free.length > 0 && (
        <div className="mt-4 flex items-center gap-2 text-sm">
          <select
            className="rounded border border-slate-300 px-2 py-1 dark:border-slate-700 dark:bg-slate-900"
            value={adding}
            onChange={(e) => setAdding(e.target.value)}
          >
            <option value="">{tr("p.kwetsbaarheden.baseline.eigen_profiel_voor_cluster")}</option>
            {free.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
          {adding && <AddCluster id={adding} onDone={() => setAdding("")} />}
        </div>
      )}
    </Card>
  );
}

function AddCluster({ id, onDone }: { id: string; onDone: () => void }) {
  const save = useSaveBaseline();
  return (
    <Button
      variant="secondary"
      disabled={save.isPending}
      onClick={() =>
        save.mutate(
          {
            cluster_id: id,
            mode: "auto",
            ssh: true,
            sysctl: true,
            files: true,
            services: true,
            password_auth: false,
          },
          { onSuccess: onDone },
        )
      }
    >
      {tr("common.toevoegen")}</Button>
  );
}

function ProfileRow({ p, isAdmin }: { p: BaselineProfile; isAdmin: boolean }) {
  const save = useSaveBaseline();
  const title = p.cluster_id ? tr("p.kwetsbaarheden.baseline.cluster", { cluster_name: p.cluster_name }) : (baselineKindLabel[p.scope as keyof typeof baselineKindLabel] ?? p.scope);
  const put = (patch: Partial<BaselineProfile>) => {
    const n = { ...p, ...patch };
    if (!n.ssh) n.password_auth = false;
    save.mutate({
      scope: p.cluster_id ? undefined : p.scope,
      cluster_id: p.cluster_id ?? undefined,
      mode: n.mode,
      ssh: n.ssh,
      sysctl: n.sysctl,
      files: n.files,
      services: n.services,
      password_auth: n.password_auth,
    });
  };
  return (
    <div className="rounded-md border border-slate-200 p-3 dark:border-slate-800">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{title}</span>
        <Badge tone={modeTone[p.mode]}>{modes.find((m) => m.key === p.mode)?.label ?? p.mode}</Badge>
        {p.builtin ? (
          <span className="text-xs text-slate-500">{tr("p.kwetsbaarheden.baseline.standaard")}</span>
        ) : (
          p.updated_at && (
            <span className="text-xs text-slate-500">
              {tr("p.kwetsbaarheden.baseline.aangepast", { ago: ago(p.updated_at) })}{p.updated_by ? ` door ${p.updated_by}` : ""}
            </span>
          )
        )}
        {isAdmin && (
          <div className="ml-auto flex flex-wrap gap-1">
            {modes.map((m) => (
              <Button
                key={m.key}
                variant={p.mode === m.key ? "primary" : "ghost"}
                title={m.help}
                disabled={save.isPending}
                onClick={() => put({ mode: m.key })}
              >
                {m.label}
              </Button>
            ))}
            {!p.builtin && (
              <Button
                variant="ghost"
                disabled={save.isPending}
                onClick={() =>
                  save.mutate({
                    scope: p.cluster_id ? undefined : p.scope,
                    cluster_id: p.cluster_id ?? undefined,
                    reset: true,
                  })
                }
              >
                {p.cluster_id ? tr("common.verwijderen") : tr("p.kwetsbaarheden.baseline.standaard_2")}
              </Button>
            )}
          </div>
        )}
      </div>
      <div className="mt-2 grid gap-1 text-sm md:grid-cols-2">
        {parts.map((x) => (
          <label key={x.key} className="flex items-start gap-2" title={x.help}>
            <input type="checkbox" checked={p[x.key]} disabled={!isAdmin || save.isPending} onChange={(e) => put({ [x.key]: e.target.checked })} />
            <span>
              {x.label}
              <span className="block text-xs text-slate-500">{x.help}</span>
            </span>
          </label>
        ))}
        <label className="flex items-start gap-2">
          <input
            type="checkbox"
            checked={p.password_auth}
            disabled={!isAdmin || !p.ssh || save.isPending}
            onChange={(e) => put({ password_auth: e.target.checked })}
          />
          <span>
            {tr("p.kwetsbaarheden.baseline.wachtwoorden_uit_opt_in")}<span className="block text-xs text-slate-500">{tr("p.kwetsbaarheden.baseline.passwordauthentication_no_alleen_op_node")}</span>
          </span>
        </label>
      </div>
      {save.isError && <Alert>{(save.error as Error).message}</Alert>}
    </div>
  );
}

function Nodes({ nodes }: { nodes: BaselineNode[] }) {
  const rules = useHardening().data?.rules;
  const title = useMemo(() => new Map((rules ?? []).map((r) => [r.id, r.title])), [rules]);
  const [all, setAll] = useState(false);
  const shown = all
    ? nodes
    : nodes.filter((n) => n.pending.length > 0 || n.held.length > 0 || (n.note && n.mode !== "uit" && n.kind !== "appliance"));
  return (
    <Card title={tr("common.per_node")}>
      <label className="mb-2 flex items-center gap-2 text-sm">
        <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> {" "}{tr("p.kwetsbaarheden.baseline.ook_nodes_die_al_volgens")}</label>
      {shown.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.kwetsbaarheden.baseline.alle_nodes_staan_volgens_hun")}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.node")}</th>
                <th className={thClass}>{tr("common.soort")}</th>
                <th className={thClass}>{tr("common.stand")}</th>
                <th className={thClass}>{tr("p.kwetsbaarheden.baseline.nog_te_doen")}</th>
                <th className={thClass}>{tr("p.kwetsbaarheden.baseline.fout_met_oorzaak")}</th>
                <th className={thClass}>{tr("p.kwetsbaarheden.baseline.laatste_keer")}</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((n) => (
                <tr key={n.node_id}>
                  <td className={tdClass}>
                    <Link href={`/nodes/detail?id=${n.node_id}`} className="font-medium hover:underline">
                      {n.hostname}
                    </Link>
                    {n.cluster_name && <div className="text-xs text-slate-500">{n.cluster_name}</div>}
                  </td>
                  <td className={tdClass}>{baselineKindLabel[n.kind]}</td>
                  <td className={tdClass}>
                    <Badge tone={modeTone[n.mode]}>{modes.find((m) => m.key === n.mode)?.label ?? n.mode}</Badge>
                    {n.note && <div className="mt-1 text-xs text-slate-500">{n.note}</div>}
                  </td>
                  <td className={tdClass}>
                    {n.pending.length === 0 ? "–" : <span title={n.pending.map((r) => title.get(r) ?? r).join("\n")}>{n.pending.join(", ")}</span>}
                  </td>
                  <td className={tdClass}>
                    {n.held.length === 0
                      ? "–"
                      : n.held.map((h) => (
                          <div key={h.rule} className="text-xs">
                            <span className="font-medium">{h.rule}</span>: {h.cause}
                            <span className="text-slate-500">
                              {" "}
                              {tr("p.kwetsbaarheden.baseline.opnieuw_na")}{" "}
                              {new Date(h.until).toLocaleTimeString(fmtLocale(), {
                                hour: "2-digit",
                                minute: "2-digit",
                              })}
                              )
                            </span>
                          </div>
                        ))}
                  </td>
                  <td className={tdClass}>
                    {n.last_run ? (
                      <>
                        <Badge tone={fixTone(n.last_run.status)}>{fixStatusLabel(n.last_run.status)}</Badge>
                        <div className="text-xs text-slate-500">{ago(n.last_run.created_at)}</div>
                        {n.last_run.check_note && <div className="text-xs text-slate-500">{n.last_run.check_note}</div>}
                      </>
                    ) : (
                      "–"
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}
