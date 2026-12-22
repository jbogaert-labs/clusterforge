"use client";

import Link from "next/link";
import { useState, type ReactNode } from "react";
import { Empty, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { fileName } from "@/components/pve/Media";
import { Alert, Button, Card } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { guestHref, guestLabel, storesWith, useGuestConfigs, usePerStorage, type Datacenter, type PveResource, type StorageItem } from "@/lib/pve";
import { tr } from "@/lib/tr";

// Opruimen (fase 26 M5): wat ruimte inneemt maar door niemand gebruikt wordt.
//  - wezen: schijven van een gast-ID die niet meer bestaat;
//  - ongebruikte schijven (unusedN) die nog aan een gast hangen;
//  - ISO's die in geen enkel cd-station zitten;
//  - achtergebleven terugzettests.

type Vol = StorageItem & { node: string; storage: string; shared: boolean };

export function CleanupView({ dc, res }: { dc: Datacenter; res: PveResource[] }) {
  const isAdmin = useIsAdmin();
  const guests = res.filter((r) => (r.type === "qemu" || r.type === "lxc") && r.vmid);
  const ids = new Set(guests.map((g) => g.vmid));
  const stores = storesWith(res, ["images", "rootdir", "iso"]);
  const lists = usePerStorage<StorageItem, (typeof stores)[number]>(dc.id, stores, {});
  const { configs, loading } = useGuestConfigs(dc.id, guests);
  const { run, pending, banner } = useCallRunner(dc.id);
  const [del, setDel] = useState<Vol | null>(null);

  const vols: Vol[] = lists.flatMap((l) =>
    (l.data ?? []).map((x) => ({
      ...x,
      node: l.node,
      storage: l.storage,
      shared: l.shared,
    })),
  );
  const orphans = vols.filter((v) => (v.content === "images" || v.content === "rootdir") && v.vmid && !ids.has(v.vmid));
  const unused = configs.flatMap(({ guest, config }) =>
    Object.entries(config ?? {})
      .filter(([k]) => /^unused\d+$/.test(k))
      .map(([k, v]) => ({
        guest,
        key: k,
        volid: String(v),
        size: vols.find((x) => x.volid === String(v))?.size,
      })),
  );
  const mounted = new Set(
    configs.flatMap(({ config }) =>
      Object.entries(config ?? {})
        .filter(([k, v]) => /^(ide|sata|scsi)\d+$/.test(k) && typeof v === "string" && v.includes("media=cdrom"))
        .map(([, v]) => String(v).split(",")[0]),
    ),
  );
  // Alleen als elke configuratie gelezen is, weten we zeker dat een ISO nergens in zit.
  const allConfigs = configs.every((c) => c.config);
  const isos = allConfigs ? vols.filter((v) => v.content === "iso" && !mounted.has(v.volid)) : [];
  const leftovers = configs.filter(({ config }) => String(config?.description ?? "").includes("clusterforge-terugzettest"));
  const errors = lists.filter((l) => l.error);
  const busy = loading || lists.some((l) => l.loading);
  const total = (xs: { size?: number }[]) => formatBytes(xs.reduce((n, x) => n + (x.size ?? 0), 0));

  return (
    <div className="space-y-4">
      {banner}
      {errors.length > 0 && (
        <Alert kind="info">
          {tr("c.pve.cleanup.niet_te_lezen")} {errors.map((e) => tr("c.pve.cleanup.op", { storage: e.storage, node: e.node })).join(", ")}
          {tr("c.pve.cleanup.wat_daar_staat_ontbreekt_hieronder")}
        </Alert>
      )}

      <Card title={tr("c.pve.cleanup.schijven_zonder_gast", { v: orphans.length ? ` (${orphans.length}, ${total(orphans)})` : "" })}>
        <p className="mb-3 text-sm text-slate-500">{tr("c.pve.cleanup.schijven_van_een_gast_id")}</p>
        {orphans.length === 0 ? (
          <Empty>{busy ? tr("common.zoeken_2") : tr("common.niets_gevonden")}</Empty>
        ) : (
          <VolTable
            rows={orphans.map((v) => ({
              key: v.node + v.volid,
              cells: [
                <span key="v" className="font-mono text-xs break-all">
                  {v.volid}
                </span>,
                `ID ${v.vmid}`,
                v.shared ? v.storage : tr("c.pve.cleanup.op", { storage: v.storage, node: v.node }),
                formatBytes(v.size),
              ],
              v,
            }))}
            head={[tr("common.schijf_2"), tr("common.van_2"), tr("common.opslag"), tr("common.grootte")]}
            isAdmin={isAdmin}
            pending={pending}
            onDelete={setDel}
          />
        )}
      </Card>

      <Card title={tr("c.pve.cleanup.ongebruikte_schijven") + `${unused.length ? ` (${unused.length})` : ""}`}>
        <p className="mb-3 text-sm text-slate-500">{tr("c.pve.cleanup.losgekoppelde_schijven_die_nog_bij")}</p>
        {unused.length === 0 ? (
          <Empty>{busy ? tr("common.zoeken_2") : tr("common.niets_gevonden")}</Empty>
        ) : (
          <div className="relative -mx-4 overflow-x-auto sm:mx-0">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.gast")}</th>
                  <th className={thClass}>{tr("common.schijf_2")}</th>
                  <th className={thClass}>{tr("common.grootte")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {unused.map((u) => (
                  <tr key={`${u.guest.vmid}-${u.key}`}>
                    <td className={tdClass}>
                      <Link
                        href={
                          guestHref(dc.id, {
                            node: u.guest.node,
                            type: u.guest.type,
                            vmid: u.guest.vmid,
                          }) + "&tab=hardware"
                        }
                        className="font-medium hover:underline"
                      >
                        {guestLabel(u.guest.type as "qemu" | "lxc")} {u.guest.vmid} {u.guest.name}
                      </Link>
                    </td>
                    <td className={tdClass + " font-mono text-xs break-all"}>
                      {u.key}: {u.volid}
                    </td>
                    <td className={tdClass}>{u.size ? formatBytes(u.size) : "–"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Card title={tr("c.pve.cleanup.isos") + `${isos.length ? ` (${isos.length}, ${total(isos)})` : ""}`}>
        {isos.length === 0 ? (
          <Empty>{busy ? tr("common.zoeken_2") : !allConfigs ? tr("c.pve.cleanup.niet_van_elke_gast_de") : tr("c.pve.cleanup.elke_iso_zit_in_een")}</Empty>
        ) : (
          <VolTable
            rows={isos.map((v) => ({
              key: v.node + v.volid,
              cells: [
                <span key="v" className="break-all">
                  {fileName(v.volid)}
                </span>,
                v.shared ? v.storage : tr("c.pve.cleanup.op", { storage: v.storage, node: v.node }),
                formatBytes(v.size),
              ],
              v,
            }))}
            head={["ISO", tr("common.opslag"), tr("common.grootte")]}
            isAdmin={isAdmin}
            pending={pending}
            onDelete={setDel}
          />
        )}
      </Card>

      {leftovers.length > 0 && (
        <Card title={tr("c.pve.cleanup.achtergebleven_terugzettests")}>
          <p className="mb-3 text-sm text-slate-500">{tr("c.pve.cleanup.een_terugzettest_ruimt_zichzelf_op")}</p>
          <ul className="space-y-1 text-sm">
            {leftovers.map(({ guest }) => (
              <li key={guest.vmid}>
                <Link
                  href={guestHref(dc.id, {
                    node: guest.node,
                    type: guest.type,
                    vmid: guest.vmid,
                  })}
                  className="hover:underline"
                >
                  {guestLabel(guest.type as "qemu" | "lxc")} {guest.vmid} {guest.name} {tr("c.pve.cleanup.op_2", { node: guest.node })}
                </Link>
              </li>
            ))}
          </ul>
        </Card>
      )}

      {del && (
        <TypedConfirm
          title={tr("common.f.weghalen", { name: fileName(del.volid) })}
          expect={del.volid}
          confirmLabel={tr("common.weghalen")}
          pending={pending}
          onClose={() => setDel(null)}
          onConfirm={(typed) =>
            void run({
              method: "delete",
              path: `/nodes/${del.node}/storage/${del.storage}/content/${del.volid}`,
              confirm: typed,
            }).then((ok) => ok && setDel(null))
          }
        >
          <p className="text-sm">{tr("c.pve.cleanup.op_wordt_gewist_dat_kan", { formatBytes: formatBytes(del.size), storage: del.storage })}</p>
          {del.shared && del.vmid ? <p className="text-sm">{tr("c.pve.cleanup.deze_opslag_is_gedeeld_gebruikt", { vmid: del.vmid })}</p> : null}
        </TypedConfirm>
      )}
    </div>
  );
}

function VolTable({
  head,
  rows,
  isAdmin,
  pending,
  onDelete,
}: {
  head: string[];
  rows: { key: string; cells: ReactNode[]; v: Vol }[];
  isAdmin: boolean;
  pending: boolean;
  onDelete: (v: Vol) => void;
}) {
  return (
    <div className="relative -mx-4 overflow-x-auto sm:mx-0">
      <table className={tableClass}>
        <thead>
          <tr>
            {head.map((h) => (
              <th key={h} className={thClass}>
                {h}
              </th>
            ))}
            <th className={`${thClass} relative`}>
              <span className="sr-only">{tr("common.acties")}</span>
            </th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {rows.map((r) => (
            <tr key={r.key}>
              {r.cells.map((c, i) => (
                <td key={i} className={tdClass}>
                  {c}
                </td>
              ))}
              <td className={tdClass + " text-right"}>
                {isAdmin && (
                  <Button variant="secondary" disabled={pending} onClick={() => onDelete(r.v)}>
                    {tr("common.weghalen")}
                  </Button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
