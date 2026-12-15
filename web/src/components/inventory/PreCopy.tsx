"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { api, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { tr, fmtLocale } from "@/lib/tr";

// Plugin veiligheidskopie (Jonas 7/12): bij Bijwerken de vinkjes Snapshot
// vooraf en Dump vooraf, standaard aan bij een update die de database kan
// migreren, en de kopieën die eerder genomen zijn met hoe je terugzet.

export type PreCopyAdvice = components["schemas"]["PreCopyAdvice"];

function size(b: number): string {
  if (b <= 0) return tr("c.inventory.precopy.grootte_onbekend");
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = b;
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(i > 1 ? 1 : 0)} ${u[i]}`;
}

export function PreCopyChoice({
  advice,
  snapshot,
  dump,
  onSnapshot,
  onDump,
}: {
  advice: PreCopyAdvice;
  snapshot: boolean;
  dump: boolean;
  onSnapshot: (v: boolean) => void;
  onDump: (v: boolean) => void;
}) {
  const dbs = advice.databases ?? [];
  const big = dbs.some((d) => d.big);
  return (
    <div className="space-y-2 rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700">
      <p className="font-medium">{tr("c.inventory.precopy.veiligheidskopie_vooraf")}</p>
      {advice.migration ? (
        <p className="text-amber-800 dark:text-amber-300">
          {tr("c.inventory.precopy.deze_update_kan_de_database", { reason: advice.reason })}</p>
      ) : (
        <p className="text-slate-600 dark:text-slate-400">
          {dbs.length > 0
            ? tr("c.inventory.precopy.geen_nieuwe_versie_dus_geen")
            : tr("c.inventory.precopy.dit_cluster_heeft_geen_database")}
        </p>
      )}
      <label className="flex items-start gap-2">
        <input
          type="checkbox"
          className="mt-1"
          checked={snapshot}
          onChange={(e) => onSnapshot(e.target.checked)}
        />
        <span>
          {tr("c.inventory.precopy.snapshot_vooraf")}<span className="block text-slate-500">
            {tr("c.inventory.precopy.een_proxmox_snapshot_van_elke")}</span>
        </span>
      </label>
      <label className="flex items-start gap-2">
        <input
          type="checkbox"
          className="mt-1"
          checked={dump}
          disabled={dbs.length === 0}
          onChange={(e) => onDump(e.target.checked)}
        />
        <span>
          {tr("c.inventory.precopy.dump_vooraf")}<span className="block text-slate-500">
            {dbs.length > 0
              ? tr("c.inventory.precopy.eerst_een_dump_van_elke", { v: dbs
                  .map((d) => `${d.name || d.engine}: ${size(d.bytes)}`)
                  .join(
                    ", ",
                  ) })
              : tr("c.inventory.precopy.geen_database_om_te_dumpen")}
          </span>
          {dump && big && (
            <span className="block text-amber-800 dark:text-amber-300">
              {tr("c.inventory.precopy.een_database_is_groter_dan")}</span>
          )}
        </span>
      </label>
      {(advice.notes ?? []).map((n, i) => (
        <p key={i} className="text-amber-800 dark:text-amber-300">
          {n}
        </p>
      ))}
      {!snapshot && !dump && advice.migration && (
        <p className="text-red-700 dark:text-red-400">
          {tr("c.inventory.precopy.zonder_snapshot_en_zonder_dump")}</p>
      )}
    </div>
  );
}

// PreCopyList toont de veiligheidskopieën van een cluster: welke kopie
// genomen werd, tot wanneer ze blijft, en hoe je terugzet.
export function PreCopyList({ clusterId }: { clusterId: string }) {
  const list = useQuery({
    queryKey: ["precopies", clusterId],
    queryFn: async () =>
      unwrap(
        await api.GET("/precopies", {
          params: { query: { cluster_id: clusterId } },
        }),
      ).items,
    retry: false,
  });
  const items = (list.data ?? []).slice(0, 8);
  if (items.length === 0) return null;
  return (
    <div className="rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700">
      <p className="font-medium">{tr("c.inventory.precopy.eerdere_veiligheidskopieen_van_dit_clust")}</p>
      <ul className="mt-1 space-y-1">
        {items.map((c) => (
          <li key={c.kind + c.id}>
            <span className="font-medium">
              {c.kind === "snapshot" ? tr("common.snapshot") : tr("c.inventory.precopy.dump")}
            </span>{" "}
            {tr("c.inventory.precopy.van", { what: c.what, name: c.name })}{" "}{new Date(c.at).toLocaleString(fmtLocale())}
            {c.kind === "dump" && c.status !== "ok" ? `, ${c.status}` : ""}
            {c.kind === "dump" && c.bytes > 0 ? `, ${size(c.bytes)}` : ""}
            {c.rolled_back ? tr("c.inventory.precopy.al_eens_teruggezet") : ""}
            {c.expires_at
              ? tr("c.inventory.precopy.blijft_tot", { v: new Date(c.expires_at).toLocaleDateString(fmtLocale()) })
              : ""}
            .{" "}
            <Link href={c.href} className="underline" title={c.restore}>
              {tr("common.terugzetten")}</Link>
            <span className="block text-slate-500">{c.restore}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
