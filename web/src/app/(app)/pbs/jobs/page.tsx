"use client";

import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { CallForm, keepFields, PbsGate, scheduleHint, usePbsRunner, when, type FormField } from "@/components/pbs/bits";
import { ActionMenu } from "@/components/pve/bits";
import { Tile as Win, TileGrid } from "@/components/Tiles";
import { Badge, Button, Card, cx, PageHeader } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { usePbsGet, type PbsServer } from "@/lib/pbs";
import { tr } from "@/lib/tr";

export default function PbsJobsPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.pbs.jobs.jobs")}
        description={tr("p.pbs.jobs.wat_de_backup_server_vanzelf")}
      />
      <Suspense>
        <PbsGate>{(s) => <JobsView key={s.node_id} srv={s} />}</PbsGate>
      </Suspense>
    </div>
  );
}

type Job = Record<string, string | number | boolean | undefined> & {
  id: string;
  store: string;
  schedule?: string;
  disable?: boolean;
  comment?: string;
  ns?: string;
  "last-run-state"?: string;
  "last-run-endtime"?: number;
  "next-run"?: number;
};

type Kind = "prune" | "verify" | "sync";

function JobsView({ srv }: { srv: PbsServer }) {
  return (
    <TileGrid>
      <Win wide>
        <GCCard srv={srv} />
      </Win>
      <Win wide>
        <JobCard srv={srv} kind="prune" />
      </Win>
      <Win wide>
        <JobCard srv={srv} kind="verify" />
      </Win>
      <Win wide>
        <JobCard srv={srv} kind="sync" />
      </Win>
      <Win>
        <RemotesCard srv={srv} />
      </Win>
      <Win>
        <TrafficCard srv={srv} />
      </Win>
    </TileGrid>
  );
}

function LastRun({ j }: { j: { "last-run-state"?: string; "last-run-endtime"?: number } }) {
  const st = j["last-run-state"];
  if (!st) return <span className="text-slate-500">{tr("common.nog_niet")}</span>;
  const bad = st !== "OK" && !st.startsWith("WARNINGS");
  return (
    <span className="whitespace-nowrap">
      <Badge tone={bad ? "red" : st === "OK" ? "green" : "amber"}>{st.length > 36 ? st.slice(0, 36) + "…" : st}</Badge>
      <span className="ml-2 text-xs text-slate-500">{when(j["last-run-endtime"])}</span>
    </span>
  );
}

function GCCard({ srv }: { srv: PbsServer }) {
  const id = srv.node_id;
  const isAdmin = useIsAdmin();
  const q = usePbsGet<Job[]>(id, "/admin/gc");
  const { run, pending, banner } = usePbsRunner(id);
  const [edit, setEdit] = useState<Job | null>(null);
  return (
    <Card title={tr("p.pbs.jobs.garbage_collection")}>
      <div className="space-y-3">
        <p className="text-sm text-slate-500">{tr("p.pbs.jobs.geeft_de_ruimte_van_verwijderde")}</p>
        {banner}
        <QueryState q={q}>
          {(q.data ?? []).length === 0 ? (
            <Empty>{tr("p.pbs.jobs.geen_datastores")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.datastore")}</th>
                    <th className={thClass}>{tr("common.schema")}</th>
                    <th className={thClass}>{tr("common.laatste_keer")}</th>
                    <th className={cx(thClass, "hidden md:table-cell")}>{tr("common.volgende")}</th>
                    {isAdmin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((j) => (
                    <tr key={j.store}>
                      <td className={cx(tdClass, "font-medium")}>{j.store}</td>
                      <td className={cx(tdClass, "font-mono text-xs")}>{j.schedule || <span className="text-amber-700 dark:text-amber-400">{tr("common.geen_2")}</span>}</td>
                      <td className={tdClass}>
                        <LastRun j={j} />
                      </td>
                      <td className={cx(tdClass, "hidden whitespace-nowrap text-slate-500 md:table-cell")}>{when(j["next-run"])}</td>
                      {isAdmin && (
                        <td className={cx(tdClass, "text-right")}>
                          <ActionMenu
                            disabled={pending}
                            items={[
                              { label: tr("common.nu_uitvoeren"), onClick: () => void run({ method: "create", path: `/admin/datastore/${j.store}/gc` }) },
                              { label: tr("p.pbs.jobs.schema"), onClick: () => setEdit(j) },
                            ]}
                          />
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </div>
      {edit && (
        <CallForm
          id={id}
          title={tr("p.pbs.jobs.schema_garbage_collection", { store: edit.store })}
          fields={[{ key: "gc-schedule", label: tr("common.schema"), placeholder: tr("p.pbs.jobs.daily"), hint: scheduleHint }]}
          initial={{ "gc-schedule": edit.schedule ?? "" }}
          method="set"
          path={`/config/datastore/${edit.store}`}
          submitLabel={tr("common.opslaan")}
          onClose={() => setEdit(null)}
        />
      )}
    </Card>
  );
}

const kindInfo: Record<Kind, { title: string; intro: string; word: string }> = {
  prune: { title: tr("p.pbs.jobs.prune_jobs"), intro: tr("p.pbs.jobs.halen_oude_snapshots_weg_volgens"), word: "prune-job" },
  verify: { title: tr("p.pbs.jobs.verify_jobs"), intro: tr("p.pbs.jobs.lezen_elke_back_up_terug"), word: "verify-job" },
  sync: { title: tr("p.pbs.jobs.sync_jobs"), intro: tr("p.pbs.jobs.halen_back_ups_op_van"), word: "sync-job" },
};

function fieldsFor(kind: Kind, srv: PbsServer, remotes: string[]): FormField[] {
  const stores = srv.datastores.map((d) => ({ value: d, label: d }));
  const base: FormField[] = [
    { key: "id", label: tr("common.naam"), required: true, createOnly: true, placeholder: `${kind}-1` },
    { key: "store", label: kind === "sync" ? tr("p.pbs.jobs.lokale_datastore") : tr("common.datastore"), type: "select", options: stores, createOnly: true },
    { key: "ns", label: tr("common.namespace"), placeholder: tr("p.pbs.jobs.leeg_hoofd") },
    { key: "schedule", label: tr("common.schema"), placeholder: kind === "verify" ? "sat 05:00" : tr("p.pbs.jobs.daily"), hint: scheduleHint },
  ];
  if (kind === "prune") return [...base, { key: "max-depth", label: tr("p.pbs.jobs.diepte_namespaces"), type: "number", hint: tr("p.pbs.jobs.leeg_alle_onderliggende") }, ...keepFields, { key: "comment", label: tr("common.omschrijving") }];
  if (kind === "verify")
    return [
      ...base,
      { key: "ignore-verified", label: tr("p.pbs.jobs.al_geverifieerde_overslaan"), type: "checkbox" },
      { key: "outdated-after", label: tr("p.pbs.jobs.toch_opnieuw_na_dagen"), type: "number", hint: tr("p.pbs.jobs.een_geverifieerde_back_up_opnieuw") },
      { key: "comment", label: tr("common.omschrijving") },
    ];
  return [
    ...base,
    { key: "remote", label: tr("p.pbs.jobs.remote"), type: "select", options: [{ value: "", label: tr("p.pbs.jobs.lokaal_andere_datastore_op_deze") }, ...remotes.map((r) => ({ value: r, label: r }))] },
    { key: "remote-store", label: tr("p.pbs.jobs.datastore_op_de_remote"), required: true },
    { key: "remote-ns", label: tr("p.pbs.jobs.namespace_op_de_remote") },
    {
      key: "sync-direction",
      label: tr("p.pbs.jobs.richting"),
      type: "select",
      options: [
        { value: "", label: tr("p.pbs.jobs.ophalen_pull") },
        { value: "push", label: tr("p.pbs.jobs.sturen_push_pbs_4") },
      ],
    },
    { key: "remove-vanished", label: tr("p.pbs.jobs.verdwenen_back_ups_ook_hier"), type: "checkbox" },
    { key: "transfer-last", label: tr("p.pbs.jobs.alleen_de_laatste_n_per"), type: "number" },
    { key: "group-filter", label: tr("p.pbs.jobs.groepfilter"), placeholder: tr("p.pbs.jobs.type_vm_of_group_vm") },
    { key: "rate-in", label: tr("p.pbs.jobs.bandbreedte_zoals_50mib") },
    { key: "comment", label: tr("common.omschrijving") },
  ];
}

function JobCard({ srv, kind }: { srv: PbsServer; kind: Kind }) {
  const id = srv.node_id;
  const isAdmin = useIsAdmin();
  const info = kindInfo[kind];
  const q = usePbsGet<Job[]>(id, `/admin/${kind}`);
  const remotes = usePbsGet<{ name: string }[]>(id, "/config/remote", { enabled: kind === "sync" && isAdmin, refetch: 60_000 });
  const { run, pending, banner } = usePbsRunner(id);
  const [dialog, setDialog] = useState<{ job?: Job } | null>(null);
  const fields = fieldsFor(kind, srv, (remotes.data ?? []).map((r) => r.name));
  // Testronde 30/11, punt 9: jobs voor een datastore die niet meer bestaat.
  const stale = (q.data ?? []).filter((j) => srv.datastores.length > 0 && j.store && !srv.datastores.includes(String(j.store)));
  const cleanup = async () => {
    const ok = await askConfirm(tr("p.pbs.jobs.voor_een_datastore_die_niet", { count: stale.length, word: info.word, v: stale.length === 1 ? "" : "s" }), {
      title: tr("p.pbs.jobs.oude_jobs_opruimen"),
      confirmLabel: tr("common.verwijderen"),
      danger: true,
      what: stale.map((j) => `${j.id} (${j.store})`).join(", ") + tr("p.pbs.jobs.alleen_de_job_gaat_weg"),
      undo: tr("p.pbs.jobs.maak_de_job_opnieuw_met") + info.word + ".",
    });
    if (!ok) return;
    for (const j of stale) {
      if (!(await run({ method: "delete", path: `/config/${kind}/${j.id}` }))) break;
    }
  };
  const initialOf = (j: Job) => {
    const out: Record<string, string> = {};
    for (const f of fields) {
      const v = j[f.key];
      if (v === undefined) continue;
      out[f.key] = typeof v === "boolean" ? (v ? "1" : "0") : String(v);
    }
    return out;
  };
  return (
    <Card title={info.title}>
      <div className="space-y-3">
        <p className="text-sm text-slate-500">{info.intro}</p>
        {banner}
        {isAdmin && (
          <div className="flex flex-wrap justify-end gap-2">
            {stale.length > 0 && (
              <Button variant="danger" disabled={pending} onClick={() => void cleanup()}>
                {tr("p.pbs.jobs.oude_jobs_opruimen_2", { count: stale.length })}</Button>
            )}
            <Button variant="secondary" onClick={() => setDialog({})}>
              {tr("p.pbs.jobs.nieuwe", { word: info.word })}</Button>
          </div>
        )}
        <QueryState q={q}>
          {(q.data ?? []).length === 0 ? (
            <Empty>{tr("p.pbs.jobs.nog_geen", { word: info.word })}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.job")}</th>
                    <th className={cx(thClass, "hidden sm:table-cell")}>{tr("common.schema")}</th>
                    <th className={thClass}>{tr("common.laatste_keer")}</th>
                    <th className={cx(thClass, "hidden md:table-cell")}>{tr("common.volgende")}</th>
                    {isAdmin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((j) => (
                    <tr key={j.id}>
                      <td className={tdClass}>
                        <span className="font-medium">{j.id}</span>
                        <span className="ml-1 text-xs text-slate-500">
                          {j.store}
                          {j.ns ? ` / ${j.ns}` : ""}
                          {kind === "sync" && ` ${j["sync-direction"] === "push" ? "→" : "←"} ${j.remote || tr("p.pbs.jobs.local")}:${j["remote-store"] ?? ""}`}
                        </span>
                        {j.disable && (
                          <span className="ml-2">
                            <Badge>{tr("common.uit")}</Badge>
                          </span>
                        )}
                        {stale.includes(j) && (
                          <span className="ml-2">
                            <Badge tone="red">{tr("p.pbs.jobs.datastore_bestaat_niet_meer")}</Badge>
                          </span>
                        )}
                        {j.comment && <span className="block text-xs text-slate-500">{j.comment}</span>}
                      </td>
                      <td className={cx(tdClass, "hidden font-mono text-xs sm:table-cell")}>{j.schedule || "–"}</td>
                      <td className={tdClass}>
                        <LastRun j={j} />
                      </td>
                      <td className={cx(tdClass, "hidden whitespace-nowrap text-slate-500 md:table-cell")}>{when(j["next-run"])}</td>
                      {isAdmin && (
                        <td className={cx(tdClass, "text-right")}>
                          <ActionMenu
                            disabled={pending}
                            items={[
                              { label: tr("common.nu_uitvoeren"), onClick: () => void run({ method: "create", path: `/admin/${kind}/${j.id}/run` }) },
                              { label: tr("common.wijzigen_3"), onClick: () => setDialog({ job: j }) },
                              {
                                label: j.disable ? tr("common.aanzetten") : tr("common.uitzetten"),
                                onClick: () => void run({ method: "set", path: `/config/${kind}/${j.id}`, params: { disable: j.disable ? "0" : "1" } }),
                              },
                              {
                                label: tr("common.verwijderen"),
                                danger: true,
                                onClick: async () => {
                                  if (await askConfirm(tr("p.pbs.jobs.verwijderen_de_back_ups_zelf", { word: info.word, id: j.id }), { danger: true, confirmLabel: tr("common.verwijderen") }))
                                    void run({ method: "delete", path: `/config/${kind}/${j.id}` });
                                },
                              },
                            ]}
                          />
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </div>
      {dialog && (
        <CallForm
          id={id}
          title={dialog.job ? tr("common.f.wijzigen", { name: `${info.word} ${dialog.job.id}` }) : tr("p.pbs.jobs.nieuwe", { word: info.word })}
          fields={fields}
          initial={
            dialog.job
              ? initialOf(dialog.job)
              : {
                  store: srv.datastores[0] ?? "",
                  schedule: kind === "verify" ? "sat 05:00" : "daily",
                  ...(kind === "prune" ? { "keep-last": "3", "keep-daily": "7", "keep-weekly": "4", "keep-monthly": "6" } : {}),
                  ...(kind === "verify" ? { "ignore-verified": "1", "outdated-after": "30" } : {}),
                  ...(kind === "sync" ? { remote: (remotes.data ?? [])[0]?.name ?? "" } : {}),
                }
          }
          method={dialog.job ? "set" : "create"}
          path={dialog.job ? `/config/${kind}/${dialog.job.id}` : `/config/${kind}`}
          submitLabel={dialog.job ? tr("common.opslaan") : tr("common.aanmaken")}
          onClose={() => setDialog(null)}
        />
      )}
    </Card>
  );
}

type Remote = { name: string; host: string; port?: number; "auth-id": string; fingerprint?: string; comment?: string };

const remoteFields: FormField[] = [
  { key: "name", label: tr("common.naam"), required: true, createOnly: true, placeholder: tr("p.pbs.jobs.offsite") },
  { key: "host", label: tr("common.adres"), required: true, placeholder: tr("p.pbs.jobs.pbs2_example_org_of_10") },
  { key: "port", label: tr("common.poort"), type: "number", placeholder: "8007" },
  { key: "auth-id", label: tr("p.pbs.jobs.gebruiker_of_api_token"), required: true, placeholder: tr("p.pbs.jobs.sync_pbs_of_sync_pbs") },
  { key: "password", label: tr("p.pbs.jobs.wachtwoord_of_geheim_van_het"), type: "password", hint: tr("p.pbs.jobs.gaat_versleuteld_naar_de_taak") },
  { key: "fingerprint", label: tr("p.pbs.jobs.fingerprint_van_het_certificaat"), hint: tr("p.pbs.jobs.nodig_bij_een_zelfondertekend_certificaa") },
  { key: "comment", label: tr("common.omschrijving") },
];

function RemotesCard({ srv }: { srv: PbsServer }) {
  const id = srv.node_id;
  const isAdmin = useIsAdmin();
  const q = usePbsGet<Remote[]>(id, "/config/remote", { enabled: isAdmin, refetch: 60_000 });
  const { run, pending, banner } = usePbsRunner(id);
  const [dialog, setDialog] = useState<{ r?: Remote } | null>(null);
  if (!isAdmin) return null;
  return (
    <Card title={tr("p.pbs.jobs.remotes")}>
      <div className="space-y-3">
        <p className="text-sm text-slate-500">{tr("p.pbs.jobs.andere_backup_servers_waarmee_sync")}</p>
        {banner}
        <div className="flex justify-end">
          <Button variant="secondary" onClick={() => setDialog({})}>
            {tr("p.pbs.jobs.remote_toevoegen")}</Button>
        </div>
        <QueryState q={q}>
          {(q.data ?? []).length === 0 ? (
            <Empty>{tr("p.pbs.jobs.nog_geen_remote")}</Empty>
          ) : (
            <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
              {(q.data ?? []).map((r) => (
                <li key={r.name} className="flex items-center gap-2 py-2">
                  <div className="min-w-0 flex-1">
                    <span className="font-medium">{r.name}</span>
                    <span className="ml-2 text-slate-500">
                      {r["auth-id"]} @ {r.host}
                      {r.port ? ":" + r.port : ""}
                    </span>
                  </div>
                  <ActionMenu
                    disabled={pending}
                    items={[
                      { label: tr("common.wijzigen_3"), onClick: () => setDialog({ r }) },
                      {
                        label: tr("common.verwijderen"),
                        danger: true,
                        onClick: async () => {
                          if (await askConfirm(tr("p.pbs.jobs.remote_verwijderen_sync_jobs_die", { name: r.name }), { danger: true, confirmLabel: tr("common.verwijderen") }))
                            void run({ method: "delete", path: `/config/remote/${r.name}` });
                        },
                      },
                    ]}
                  />
                </li>
              ))}
            </ul>
          )}
        </QueryState>
      </div>
      {dialog && (
        <CallForm
          id={id}
          title={dialog.r ? tr("p.pbs.jobs.remote_wijzigen", { name: dialog.r.name }) : tr("p.pbs.jobs.remote_toevoegen")}
          fields={remoteFields.map((f) => (f.key === "password" && !dialog.r ? { ...f, required: true } : f))}
          initial={
            dialog.r
              ? { host: dialog.r.host, port: dialog.r.port ? String(dialog.r.port) : "", "auth-id": dialog.r["auth-id"], fingerprint: dialog.r.fingerprint ?? "", comment: dialog.r.comment ?? "" }
              : {}
          }
          method={dialog.r ? "set" : "create"}
          path={dialog.r ? `/config/remote/${dialog.r.name}` : "/config/remote"}
          submitLabel={dialog.r ? tr("common.opslaan") : tr("common.toevoegen")}
          onClose={() => setDialog(null)}
        />
      )}
    </Card>
  );
}

type Traffic = { name: string; "rate-in"?: string; "rate-out"?: string; network?: string[]; timeframe?: string[]; comment?: string };

function TrafficCard({ srv }: { srv: PbsServer }) {
  const id = srv.node_id;
  const isAdmin = useIsAdmin();
  const q = usePbsGet<Traffic[]>(id, "/config/traffic-control", { refetch: 60_000 });
  const { run, pending, banner } = usePbsRunner(id);
  const [open, setOpen] = useState(false);
  return (
    <Card title={tr("p.pbs.jobs.bandbreedte")}>
      <div className="space-y-3">
        <p className="text-sm text-slate-500">{tr("p.pbs.jobs.beperk_back_ups_en_sync")}</p>
        {banner}
        {isAdmin && (
          <div className="flex justify-end">
            <Button variant="secondary" onClick={() => setOpen(true)}>
              {tr("common.regel_toevoegen")}</Button>
          </div>
        )}
        <QueryState q={q}>
          {(q.data ?? []).length === 0 ? (
            <Empty>{tr("p.pbs.jobs.geen_regels_alles_op_volle")}</Empty>
          ) : (
            <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
              {(q.data ?? []).map((t) => (
                <li key={t.name} className="flex items-center gap-2 py-2">
                  <div className="min-w-0 flex-1">
                    <span className="font-medium">{t.name}</span>
                    <span className="ml-2 text-slate-500">
                      {tr("p.pbs.jobs.in_uit", { v: t["rate-in"] ?? "∞", v2: t["rate-out"] ?? "∞", network: (t.network ?? []).join(", "), v3: t.timeframe?.length ? ` · ${t.timeframe.join(", ")}` : "" })}</span>
                  </div>
                  {isAdmin && (
                    <Button
                      variant="secondary-danger"
                      disabled={pending}
                      onClick={async () => {
                        if (await askConfirm(tr("p.pbs.jobs.regel_verwijderen", { name: t.name }), { danger: true, confirmLabel: tr("common.verwijderen") })) void run({ method: "delete", path: `/config/traffic-control/${t.name}` });
                      }}
                    >
                      {tr("common.weg_2")}</Button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </QueryState>
      </div>
      {open && (
        <CallForm
          id={id}
          title={tr("p.pbs.jobs.bandbreedteregel")}
          fields={[
            { key: "name", label: tr("common.naam"), required: true, placeholder: tr("p.pbs.jobs.overdag") },
            { key: "network", label: tr("common.netwerk"), required: true, placeholder: tr("p.pbs.jobs.n0_0_0_0_0") },
            { key: "rate-in", label: tr("p.pbs.jobs.inkomend"), placeholder: "50MiB" },
            { key: "rate-out", label: tr("common.uitgaand"), placeholder: "20MiB" },
            { key: "timeframe", label: tr("p.pbs.jobs.tijdvenster"), placeholder: "mon..fri 08:00-18:00", hint: tr("p.pbs.jobs.leeg_altijd") },
            { key: "comment", label: tr("common.omschrijving") },
          ]}
          initial={{ network: "0.0.0.0/0" }}
          method="create"
          path="/config/traffic-control"
          submitLabel={tr("common.toevoegen")}
          onClose={() => setOpen(false)}
        />
      )}
    </Card>
  );
}
