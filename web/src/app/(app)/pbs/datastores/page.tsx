"use client";

import Link from "next/link";
import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, formatBytes, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { CallForm, keepFields, PbsGate, scheduleHint, usePbsRunner, type FormField } from "@/components/pbs/bits";
import { ActionMenu, Meter, TypedConfirm } from "@/components/pve/bits";
import { Badge, Button, Card, cx, PageHeader } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { pct, usePbsGet, usePbsOverview, type PbsServer } from "@/lib/pbs";
import { tr } from "@/lib/tr";

export default function PbsDatastoresPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.pbs.datastores.datastores")}
        description={tr("p.pbs.datastores.de_datastores_van_de_backup")}
      />
      <Suspense>
        <PbsGate>{(s) => <DatastoresView key={s.node_id} srv={s} />}</PbsGate>
      </Suspense>
    </div>
  );
}

export type DatastoreConfig = {
  name: string;
  path: string;
  comment?: string;
  "gc-schedule"?: string;
  "verify-new"?: boolean;
  "maintenance-mode"?: string;
  notify?: string;
  "notification-mode"?: string;
  "backing-device"?: string;
  tuning?: string;
};

const createFields: FormField[] = [
  { key: "name", label: tr("common.naam"), required: true, createOnly: true, placeholder: tr("p.pbs.datastores.store1") },
  { key: "path", label: tr("common.pad"), required: true, createOnly: true, placeholder: "/mnt/datastore/store1", hint: tr("p.pbs.datastores.een_lege_map_op_een") },
  { key: "comment", label: tr("common.omschrijving") },
  { key: "gc-schedule", label: tr("p.pbs.datastores.schema_garbage_collection"), placeholder: tr("p.pbs.datastores.daily"), hint: scheduleHint },
  { key: "verify-new", label: tr("p.pbs.datastores.nieuwe_back_ups_meteen_verifieren"), type: "checkbox", hint: tr("p.pbs.datastores.kost_lezen_na_elke_back") },
];

const editFields: FormField[] = [
  ...createFields,
  {
    key: "maintenance-mode",
    label: tr("p.pbs.datastores.onderhoudsmodus"),
    type: "select",
    options: [
      { value: "", label: tr("common.uit_2") },
      { value: "type=read-only", label: tr("p.pbs.datastores.alleen_lezen_terugzetten_kan_back") },
      { value: "type=offline", label: tr("p.pbs.datastores.offline_niets") },
    ],
  },
];

type Dialog =
  | { kind: "create" }
  | { kind: "edit"; cfg: DatastoreConfig }
  | { kind: "prune"; store: string }
  | { kind: "delete"; store: string }
  | null;

function DatastoresView({ srv }: { srv: PbsServer }) {
  const id = srv.node_id;
  const isAdmin = useIsAdmin();
  const o = usePbsOverview(id);
  const cfgs = usePbsGet<DatastoreConfig[]>(id, "/config/datastore");
  const { run, pending, banner } = usePbsRunner(id);
  const [dialog, setDialog] = useState<Dialog>(null);
  const [destroy, setDestroy] = useState(false);
  const usage = new Map((o.data?.datastores ?? []).map((d) => [d.store, d]));
  const gcJob = new Map((o.data?.jobs ?? []).filter((j) => j.kind === "gc").map((j) => [j.store, j]));
  return (
    <Card title={tr("p.pbs.datastores.datastores")}>
      <div className="space-y-4">
        {banner}
        {isAdmin && (
          <div className="flex justify-end">
            <Button onClick={() => setDialog({ kind: "create" })}>{tr("p.pbs.datastores.nieuwe_datastore")}</Button>
          </div>
        )}
        <QueryState q={cfgs}>
          {(cfgs.data ?? []).length === 0 ? (
            <Empty>
              {tr("p.pbs.datastores.nog_geen_datastore_maak_er")}{" "}
              <Link href={`/pbs/systeem?pbs=${id}`} className="underline">
                {tr("p.pbs.datastores.systeem_schijven")}</Link>
              .
            </Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.naam")}</th>
                    <th className={thClass}>{tr("common.gebruik")}</th>
                    <th className={cx(thClass, "hidden md:table-cell")}>{tr("common.pad")}</th>
                    <th className={cx(thClass, "hidden sm:table-cell")}>GC</th>
                    <th className={cx(thClass, "hidden lg:table-cell")}>{tr("p.pbs.datastores.laatste_gc")}</th>
                    {isAdmin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(cfgs.data ?? [])
                    .slice()
                    .sort((a, b) => a.name.localeCompare(b.name))
                    .map((c) => {
                      const u = usage.get(c.name);
                      const gc = gcJob.get(c.name);
                      return (
                        <tr key={c.name}>
                          <td className={tdClass}>
                            <Link href={`/pbs/inhoud?pbs=${id}&store=${encodeURIComponent(c.name)}`} className="font-medium hover:underline">
                              {c.name}
                            </Link>
                            {c.comment && <span className="block text-xs text-slate-500">{c.comment}</span>}
                            {c["maintenance-mode"] && (
                              <span className="mt-1 block">
                                <Badge tone="amber">{tr("p.pbs.datastores.onderhoud")}{" "}{c["maintenance-mode"].replace("type=", "")}</Badge>
                              </span>
                            )}
                            {c["verify-new"] && (
                              <span className="mt-1 mr-1 inline-block">
                                <Badge tone="blue">{tr("p.pbs.datastores.verifieert_nieuwe")}</Badge>
                              </span>
                            )}
                          </td>
                          <td className={cx(tdClass, "min-w-44")}>
                            {u ? (
                              u.error ? (
                                <span className="text-red-600 dark:text-red-400">{u.error}</span>
                              ) : (
                                <>
                                  <Meter value={pct(u.used, u.total)} label={tr("p.pbs.datastores.gebruik", { name: c.name })} />
                                  <span className="text-xs text-slate-500">
                                    {tr("common.van_3", { formatBytes: formatBytes(u.used), formatBytes2: formatBytes(u.total) })}</span>
                                </>
                              )
                            ) : (
                              "–"
                            )}
                          </td>
                          <td className={cx(tdClass, "hidden font-mono text-xs md:table-cell")}>{c.path}</td>
                          <td className={cx(tdClass, "hidden font-mono text-xs sm:table-cell")}>{c["gc-schedule"] || <span className="text-amber-700 dark:text-amber-400">{tr("common.geen_2")}</span>}</td>
                          <td className={cx(tdClass, "hidden whitespace-nowrap lg:table-cell")}>
                            {gc?.["last-run-state"] ? (
                              <Badge tone={gc["last-run-state"] === "OK" ? "green" : "red"}>{gc["last-run-state"].slice(0, 30)}</Badge>
                            ) : (
                              "–"
                            )}
                          </td>
                          {isAdmin && (
                            <td className={cx(tdClass, "text-right")}>
                              <ActionMenu
                                disabled={pending}
                                items={[
                                  { label: tr("p.pbs.datastores.garbage_collection_nu"), onClick: () => void run({ method: "create", path: `/admin/datastore/${c.name}/gc` }) },
                                  {
                                    label: tr("p.pbs.datastores.alles_verifieren"),
                                    onClick: async () => {
                                      if (await askConfirm(tr("p.pbs.datastores.alle_back_ups_in_verifieren", { name: c.name }), { confirmLabel: tr("p.pbs.datastores.verifieren") }))
                                        void run({ method: "create", path: `/admin/datastore/${c.name}/verify`, params: { "ignore-verified": "1" } });
                                    },
                                  },
                                  { label: tr("p.pbs.datastores.prune"), onClick: () => setDialog({ kind: "prune", store: c.name }) },
                                  { label: tr("common.wijzigen_3"), onClick: () => setDialog({ kind: "edit", cfg: c }) },
                                  {
                                    label: c["maintenance-mode"] ? tr("p.pbs.datastores.onderhoud_uit") : tr("p.pbs.datastores.alleen_lezen_onderhoud"),
                                    onClick: () =>
                                      void run(
                                        c["maintenance-mode"]
                                          ? { method: "set", path: `/config/datastore/${c.name}`, params: { delete: "maintenance-mode" } }
                                          : { method: "set", path: `/config/datastore/${c.name}`, params: { "maintenance-mode": "type=read-only" } },
                                      ),
                                  },
                                  { label: tr("p.pbs.datastores.verwijderen"), danger: true, onClick: () => setDialog({ kind: "delete", store: c.name }) },
                                ]}
                              />
                            </td>
                          )}
                        </tr>
                      );
                    })}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </div>
      {dialog?.kind === "create" && (
        <CallForm id={id} title={tr("p.pbs.datastores.nieuwe_datastore")} fields={createFields} initial={{ "gc-schedule": "daily" }} method="create" path="/config/datastore" submitLabel={tr("common.aanmaken")} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "edit" && (
        <CallForm
          id={id}
          title={tr("p.pbs.datastores.datastore_wijzigen", { name: dialog.cfg.name })}
          fields={editFields}
          initial={{
            comment: dialog.cfg.comment ?? "",
            "gc-schedule": dialog.cfg["gc-schedule"] ?? "",
            "verify-new": dialog.cfg["verify-new"] ? "1" : "0",
            "maintenance-mode": dialog.cfg["maintenance-mode"] ?? "",
          }}
          method="set"
          path={`/config/datastore/${dialog.cfg.name}`}
          submitLabel={tr("common.opslaan")}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "prune" && (
        <CallForm
          id={id}
          title={tr("p.pbs.datastores.prune_in", { store: dialog.store })}
          intro={tr("p.pbs.datastores.prune_haalt_oude_snapshots_weg")}
          fields={[...keepFields, { key: "dry-run", label: tr("p.pbs.datastores.op_proef_niets_verwijderen"), type: "checkbox" }]}
          initial={{ "keep-last": "3", "keep-daily": "7", "keep-weekly": "4", "keep-monthly": "6", "dry-run": "1" }}
          method="create"
          path={`/admin/datastore/${dialog.store}/prune-datastore`}
          submitLabel={tr("p.pbs.datastores.prune_starten")}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "delete" && (
        <TypedConfirm
          title={tr("p.pbs.datastores.datastore_verwijderen", { store: dialog.store })}
          expect={dialog.store}
          confirmLabel={tr("common.verwijderen")}
          pending={pending}
          onClose={() => setDialog(null)}
          onConfirm={(typed) => {
            void run({ method: "delete", path: `/config/datastore/${dialog.store}`, params: destroy ? { "destroy-data": "1" } : {}, confirm: typed });
            setDialog(null);
          }}
        >
          <p>{tr("p.pbs.datastores.de_datastore_verdwijnt_uit_pbs")}</p>
          <label className="flex items-start gap-2">
            <input type="checkbox" className="mt-0.5" checked={destroy} onChange={(e) => setDestroy(e.target.checked)} />
            <span className={cx(destroy && "font-medium text-red-700 dark:text-red-300")}>{tr("p.pbs.datastores.ook_alle_back_ups_op")}</span>
          </label>
        </TypedConfirm>
      )}
    </Card>
  );
}
