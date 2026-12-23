"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useMemo, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import { usePveHosts } from "@/lib/pvehosts";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Testronde 30/11, punt 13: spelmodus. Zet op een Proxmox-host die ook een
// werkplek is gasten tijdelijk uit, met een herinnering na een aantal uur.
// Je kiest zelf welke; een cluster dat daardoor onder zijn volle bezetting
// zakt, geeft een waarschuwing die je eerst bevestigt. Stoppen start de
// gasten weer, ook met bevestiging. Volgt internal/pvehost/gamemode.go.

type GameCluster = { id: string; name: string; environment: string; node: string; members: number; running: number };
type GameGuest = {
  vmid: number;
  type: "lxc" | "qemu";
  name: string;
  status: string;
  onboot: boolean;
  tags?: string[];
  cluster?: GameCluster;
  previous: boolean;
};
type GameMode = { id: string; node_id: string; hostname: string; pve_node: string; vmids: number[]; started_at: string; remind_at: string };
type GameView = { host: { node_id: string; hostname: string; pve_node: string }; guests: GameGuest[]; active?: GameMode };

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { weekday: "short", hour: "2-digit", minute: "2-digit" });

// gameWarnings volgt pvehost.GameWarnings.
function gameWarnings(guests: GameGuest[], picked: Set<number>): string[] {
  const by = new Map<string, { c: GameCluster; stop: number }>();
  for (const g of guests) {
    if (!g.cluster || g.status !== "running" || !picked.has(g.vmid)) continue;
    const im = by.get(g.cluster.id) ?? { c: g.cluster, stop: 0 };
    im.stop++;
    by.set(g.cluster.id, im);
  }
  const out: string[] = [];
  for (const { c, stop } of by.values()) {
    const after = Math.max(c.running - stop, 0);
    if (after >= c.members) continue;
    let w = tr("p.proxmox.spelmodus.cluster_zakt_van_naar", { name: c.name, running: c.running, members: c.members, after });
    if (after === 0) w += tr("p.proxmox.spelmodus.en_ligt_dan_plat");
    else if (after * 2 <= c.members) w += tr("p.proxmox.spelmodus.en_verliest_zijn_meerderheid_quorum");
    if (c.environment === "prod") w += tr("common.f.productie_suffix");
    out.push(w);
  }
  return out;
}

export default function GameModePage() {
  return (
    <Suspense>
      <GameModeInner />
    </Suspense>
  );
}

function GameModeInner() {
  const sp = useSearchParams();
  const router = useRouter();
  const hosts = usePveHosts();
  const list = (hosts.data?.hosts ?? []).filter((h) => h.online);
  const node = sp.get("node") ?? list[0]?.node_id ?? "";
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.proxmox.spelmodus.spelmodus")}
        description={tr("p.proxmox.spelmodus.zet_gasten_op_een_proxmox")}
      />
      <QueryState q={hosts}>
        {list.length === 0 ? (
          <Empty>{tr("p.proxmox.spelmodus.geen_proxmox_host_met_een")}</Empty>
        ) : (
          <>
            <label className="flex items-center gap-2 text-sm">
              {tr("common.host")}<select
                className="rounded border border-slate-300 bg-white px-2 py-1 dark:border-slate-700 dark:bg-slate-900"
                value={node}
                onChange={(e) => router.replace(`/proxmox/spelmodus?node=${e.target.value}`)}
              >
                {list.map((h) => (
                  <option key={h.node_id} value={h.node_id}>
                    {h.hostname}
                    {h.pve_node !== h.hostname ? ` (${h.pve_node})` : ""}
                  </option>
                ))}
              </select>
            </label>
            {node && <HostGameMode key={node} node={node} />}
          </>
        )}
      </QueryState>
    </div>
  );
}

function HostGameMode({ node }: { node: string }) {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["game-mode", node],
    queryFn: () => call<GameView>("GET", `/game-mode?node=${node}`),
    refetchInterval: 15_000,
  });
  const [picked, setPicked] = useState<Set<number> | null>(null);
  const [hours, setHours] = useState(4);
  const [msg, setMsg] = useState<string | null>(null);
  const guests = useMemo(() => q.data?.guests ?? [], [q.data]);
  const active = q.data?.active;
  // De vorige keuze staat al aangevinkt, zolang je zelf niets veranderde.
  const sel = picked ?? new Set(guests.filter((g) => g.previous).map((g) => g.vmid));
  const warnings = gameWarnings(guests, sel);
  const done = (r: { job_ids: string[] }, what: string) => {
    setMsg(tr("p.proxmox.spelmodus.gestart_zie_taken_voor_het", { what, count: r.job_ids.length, v: r.job_ids.length === 1 ? tr("common.woord.taak") : tr("common.woord.taken") }));
    void qc.invalidateQueries({ queryKey: ["game-mode", node] });
    void qc.invalidateQueries({ queryKey: ["attention"] });
  };
  const start = useMutation({
    mutationFn: () => call<{ job_ids: string[] }>("POST", "/game-mode/start", { node_id: node, vmids: [...sel], hours, accept_degraded: warnings.length > 0 }),
    onSuccess: (r) => done(r, tr("p.proxmox.spelmodus.spelmodus_gestart")),
    onError: (e) => setMsg(String(e)),
  });
  const end = useMutation({
    mutationFn: (startGuests: boolean) => call<{ job_ids: string[] }>("POST", "/game-mode/end", { node_id: node, start: startGuests }),
    onSuccess: (r) => done(r, tr("p.proxmox.spelmodus.spelmodus_gestopt")),
    onError: (e) => setMsg(String(e)),
  });
  const toggle = (id: number) => {
    const next = new Set(sel);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    setPicked(next);
  };
  const chosen = guests.filter((g) => sel.has(g.vmid));
  const onStart = async () => {
    const ok = await askConfirm(tr("p.proxmox.spelmodus.netjes_afsluiten_voor_uur", { count: chosen.length, v: chosen.length === 1 ? "gast" : "gasten", hours }), {
      title: tr("p.proxmox.spelmodus.spelmodus_starten"),
      confirmLabel: warnings.length ? tr("p.proxmox.spelmodus.toch_uitzetten") : tr("common.uitzetten"),
      danger: warnings.length > 0,
      what: (
        <>
          {chosen.map((g) => `${g.name || g.vmid} (${g.vmid})`).join(", ")}.
          {warnings.length > 0 && <span className="mt-2 block font-medium text-red-700 dark:text-red-400">{tr("p.proxmox.spelmodus.let_op", { warnings: warnings.join("; ") })}</span>}
        </>
      ),
      undo: tr("p.proxmox.spelmodus.ja_spelmodus_stoppen_start_ze"),
    });
    if (ok) start.mutate();
  };
  const onEnd = async (startGuests: boolean) => {
    const ok = await askConfirm(startGuests ? tr("p.proxmox.spelmodus.spelmodus_stoppen_en_de_gasten") : tr("p.proxmox.spelmodus.spelmodus_stoppen_en_de_gasten_2"), {
      title: tr("p.proxmox.spelmodus.spelmodus_stoppen"),
      confirmLabel: startGuests ? tr("p.proxmox.spelmodus.stoppen_en_starten") : tr("common.stoppen"),
      what: startGuests
        ? tr("p.proxmox.spelmodus.de_gasten_die_nu_uit")
        : tr("p.proxmox.spelmodus.de_gasten_blijven_uit_staan"),
    });
    if (ok) end.mutate(startGuests);
  };
  return (
    <Card>
      <div className="space-y-4">
        {msg && <Alert kind="info">{msg}</Alert>}
        <QueryState q={q}>
          {active ? (
            <div className="space-y-3">
              <Alert kind="info">
                {tr("p.proxmox.spelmodus.spelmodus_loopt_sinds")}{" "}{timeFmt.format(new Date(active.started_at))}{tr("p.proxmox.spelmodus.herinnering_om")}{" "}{timeFmt.format(new Date(active.remind_at))}.{" "}
                {active.vmids.length} {active.vmids.length === 1 ? tr("p.proxmox.spelmodus.gast_staat") : tr("p.proxmox.spelmodus.gasten_staan")} {" "}{tr("p.proxmox.spelmodus.uit")}{" "}{guests.filter((g) => active.vmids.includes(g.vmid)).map((g) => `${g.name || g.vmid} (${g.status === "running" ? tr("common.draait_2") : tr("common.uit")})`).join(", ")}.
              </Alert>
              <div className="flex flex-wrap gap-2">
                <Button disabled={end.isPending} onClick={() => void onEnd(true)}>
                  {tr("p.proxmox.spelmodus.stoppen_en_gasten_starten")}</Button>
                <Button variant="secondary" disabled={end.isPending} onClick={() => void onEnd(false)}>
                  {tr("p.proxmox.spelmodus.stoppen_gasten_uit_laten")}</Button>
              </div>
            </div>
          ) : guests.length === 0 ? (
            <Empty>{tr("p.proxmox.spelmodus.geen_gasten_op_deze_host")}</Empty>
          ) : (
            <>
              <p className="text-sm text-slate-500">
                {tr("p.proxmox.spelmodus.kies_welke_gasten_uit_mogen")}</p>
              <div className="relative -mx-4 overflow-x-auto sm:mx-0">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={`${thClass} relative`}>
                        <span className="sr-only">{tr("common.kiezen")}</span>
                      </th>
                      <th className={thClass}>{tr("common.gast")}</th>
                      <th className={thClass}>{tr("common.status")}</th>
                      <th className={thClass}>{tr("common.cluster")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {guests.map((g) => (
                      <tr key={g.vmid}>
                        <td className={tdClass}>
                          <input type="checkbox" aria-label={tr("common.f.kiezen", { name: g.name || g.vmid })} checked={sel.has(g.vmid)} onChange={() => toggle(g.vmid)} />
                        </td>
                        <td className={tdClass}>
                          {g.type === "lxc" ? "CT" : "VM"} {g.vmid} {g.name}
                          {g.previous && (
                            <span className="ml-2">
                              <Badge tone="blue">{tr("p.proxmox.spelmodus.vorige_keer")}</Badge>
                            </span>
                          )}
                        </td>
                        <td className={tdClass}>{g.status === "running" ? tr("common.draait_2") : g.status === "stopped" ? tr("common.uit") : g.status}</td>
                        <td className={tdClass}>
                          {g.cluster ? (
                            <span>
                              {g.cluster.name} · {g.cluster.running}/{g.cluster.members}
                              {g.cluster.environment === "prod" && (
                                <span className="ml-2">
                                  <Badge tone="red">{tr("common.prod")}</Badge>
                                </span>
                              )}
                            </span>
                          ) : (
                            <span className="text-slate-500 dark:text-slate-400">—</span>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              {warnings.length > 0 && <Alert kind="error">{tr("p.proxmox.spelmodus.let_op", { warnings: warnings.join("; ") })}</Alert>}
              <div className="flex flex-wrap items-center gap-3">
                <label className="flex items-center gap-2 text-sm">
                  {tr("p.proxmox.spelmodus.herinnering_na")}<input
                    type="number"
                    min={1}
                    max={72}
                    value={hours}
                    onChange={(e) => setHours(Math.max(1, Math.min(72, Number(e.target.value) || 1)))}
                    className="w-20 rounded border border-slate-300 bg-white px-2 py-1 dark:border-slate-700 dark:bg-slate-900"
                  />
                  {tr("p.proxmox.spelmodus.uur")}</label>
                <Button disabled={chosen.length === 0 || start.isPending} onClick={() => void onStart()}>
                  {tr("p.proxmox.spelmodus.spelmodus_starten_2", { v: chosen.length ? ` (${chosen.length})` : "" })}</Button>
              </div>
            </>
          )}
        </QueryState>
      </div>
    </Card>
  );
}
