"use client";

import { Suspense, useState } from "react";
import { ActionDialog, ClusterStrip, JobBanner, OpnGate } from "@/components/opnsense/bits";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { readNode, useOpnAdvice, useOpnAdviceApply, useOpnAdviceIgnore, type OpnAdviceItem, type OpnCluster } from "@/lib/opnsense";
import type { Job } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

export default function OpnAdvicePage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.opnsense.advies.regeladvies")}
        description={tr("p.opnsense.advies.voorstellen_voor_je_firewallregels_uit")}
      />
      <Suspense>
        <OpnGate>{(c) => <Advice key={c.key} c={c} />}</OpnGate>
      </Suspense>
    </div>
  );
}

type Result = { kind: "success"; job: Job } | { kind: "error"; message: string } | null;

const groups: { kind: OpnAdviceItem["kind"]; title: string; tone: "green" | "blue" | "red" | "amber" | "slate" }[] = [
  { kind: "wan", title: tr("p.opnsense.advies.let_op_open_naar_internet"), tone: "red" },
  { kind: "open", title: tr("p.opnsense.advies.geblokkeerd_maar_er_luistert_iets"), tone: "green" },
  { kind: "shadow", title: tr("p.opnsense.advies.regels_die_nooit_raken"), tone: "amber" },
  { kind: "dup", title: tr("p.opnsense.advies.dubbele_regels"), tone: "amber" },
  { kind: "unused", title: tr("p.opnsense.advies.geen_treffer_in_30_dagen"), tone: "slate" },
  { kind: "vlan", title: tr("p.opnsense.advies.vlan_s_zonder_verkeer"), tone: "slate" },
  { kind: "vip", title: tr("p.opnsense.advies.naar_het_vip_na_uitrol"), tone: "blue" },
];

function Advice({ c }: { c: OpnCluster }) {
  const node = readNode(c);
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const a = useOpnAdvice(node?.node_id);
  const apply = useOpnAdviceApply(node?.node_id ?? "");
  const ignore = useOpnAdviceIgnore(node?.node_id ?? "");
  const [picked, setPicked] = useState<string[]>([]);
  const [open, setOpen] = useState(false);
  const [result, setResult] = useState<Result>(null);
  const items = a.data?.items ?? [];
  const chosen = items.filter((i) => picked.includes(i.key));

  return (
    <div className="space-y-4">
      <ClusterStrip c={c} />
      <JobBanner result={result} />
      {a.isError && <Alert>{(a.error as Error).message}</Alert>}
      {a.data?.notes.map((n) => (
        <Alert key={n} kind="info">
          {n}
        </Alert>
      ))}
      {admin && items.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Button disabled={picked.length === 0} onClick={() => setOpen(true)}>
            {tr("common.gekozen_toepassen", { count: picked.length })}</Button>
          <span className="text-slate-500">{tr("p.opnsense.advies.kies_de_voorstellen_die_je")}</span>
        </div>
      )}
      {!a.data ? (
        <Card title={tr("p.opnsense.advies.regeladvies")}>
          <p className="text-sm text-slate-500">{tr("common.laden")}</p>
        </Card>
      ) : items.length === 0 ? (
        <Card title={tr("p.opnsense.advies.regeladvies")}>
          <p className="text-sm text-slate-500">{tr("p.opnsense.advies.geen_voorstellen_de_regels_zien")}</p>
        </Card>
      ) : (
        groups
          .filter((g) => items.some((i) => i.kind === g.kind))
          .map((g) => (
            <Card key={g.kind} title={`${g.title} · ${items.filter((i) => i.kind === g.kind).length}`}>
              <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
                {items
                  .filter((i) => i.kind === g.kind)
                  .map((it) => (
                    <li key={it.key} className={`flex items-start gap-3 py-2 ${it.ignored ? "opacity-50" : ""}`}>
                      {admin && it.op !== "conflict" ? (
                        <input
                          type="checkbox"
                          className="mt-1"
                          aria-label={tr("common.kies", { title: it.title })}
                          checked={picked.includes(it.key)}
                          onChange={(e) => setPicked((p) => (e.target.checked ? [...p, it.key] : p.filter((k) => k !== it.key)))}
                        />
                      ) : (
                        <span className="w-[13px]" />
                      )}
                      <div className="min-w-0 flex-1">
                        <div>
                          <Badge tone={g.tone}>
                            {it.op === "add" ? tr("p.opnsense.advies.nieuwe_regel") : it.op === "del" ? tr("common.weg") : it.kind === "vip" ? tr("p.opnsense.advies.doel_wijzigen") : it.op === "set" ? tr("common.uitzetten_2") : it.kind === "vlan" ? tr("p.opnsense.advies.lijkt_ongebruikt") : tr("p.opnsense.advies.let_op")}
                          </Badge>{" "}
                          {it.title}
                        </div>
                        {it.detail && <div className="mt-0.5 text-xs text-slate-500">{it.detail}</div>}
                      </div>
                      {admin && (
                        <button
                          type="button"
                          className="text-xs whitespace-nowrap text-slate-500 underline"
                          onClick={() => ignore.mutate({ key: it.key, ignore: !it.ignored })}
                        >
                          {it.ignored ? tr("common.niet_meer_negeren") : tr("p.opnsense.advies.negeren")}
                        </button>
                      )}
                    </li>
                  ))}
              </ul>
            </Card>
          ))
      )}
      {open && a.data && (
        <ActionDialog
          title={tr("p.opnsense.advies.regeladvies_toepassen")}
          confirm={a.data.confirm}
          prod={c.environment === "prod"}
          label={tr("common.toepassen")}
          start={(b) => apply.mutateAsync({ keys: picked, ...b })}
          onClose={() => setOpen(false)}
          onDone={(j) => {
            setOpen(false);
            setPicked([]);
            setResult({ kind: "success", job: j });
          }}
        >
          <p>{tr("p.opnsense.advies.deze_wijzigingen_gaan_als_een", { firewall: a.data.firewall })}</p>
          <ul className="list-disc pl-5">
            {chosen.map((i) => (
              <li key={i.key}>{i.title}</li>
            ))}
          </ul>
        </ActionDialog>
      )}
    </div>
  );
}
