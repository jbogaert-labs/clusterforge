"use client";

import Link from "next/link";
import { useEffect, useState, type ReactNode } from "react";
import { QueryState } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { useOidcSession } from "@/lib/auth";
import { Alert, Badge, Button, Field, Input, Select } from "@/components/ui";
import {
  authBody,
  OPNSENSE_PROTOCOL,
  opnPlan,
  roleLabel,
  useOpnChange,
  useOpnClusterKey,
  useOpnClusters,
  type OpnCall,
  type OpnLegacyEdit,
  type OpnCluster,
  type OpnPlan,
} from "@/lib/opnsense";
import type { Job } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

// OpnGate kiest het firewallcluster (een HA-paar of een losse firewall) en
// toont de kinderen met dat cluster.
export function OpnGate({ children }: { children: (c: OpnCluster) => ReactNode }) {
  const q = useOpnClusters();
  const list = q.data?.items ?? [];
  const [key, setKey] = useOpnClusterKey(list);
  const c = list.find((x) => x.key === key);
  return (
    <QueryState q={q}>
      {list.length === 0 ? (
        <Alert kind="info">
          {tr("c.opnsense.bits.nog_geen_opnsense_firewall_met")}{" "}
          <Link href="/nodes" className="underline">
            {tr("common.nodes_agent_installeren")}</Link>{" "}
          {tr("c.opnsense.bits.de_regel_voor_opnsense_in", { OPNSENSE_PROTOCOL })}</Alert>
      ) : (
        <div className="space-y-4">
          {list.length > 1 && (
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <label htmlFor="opn-cluster" className="text-slate-500">
                {tr("common.firewall")}</label>
              <Select id="opn-cluster" value={key} onChange={(e) => setKey(e.target.value)} className="w-auto">
                {list.map((x) => (
                  <option key={x.key} value={x.key}>
                    {x.name}
                    {x.level === "crit" ? " (aandacht)" : ""}
                  </option>
                ))}
              </Select>
            </div>
          )}
          {c && children(c)}
        </div>
      )}
    </QueryState>
  );
}

const levelTone = { ok: "green", warn: "amber", crit: "red" } as const;
const levelText = { ok: tr("c.opnsense.bits.gezond"), warn: tr("common.let_op"), crit: tr("common.aandacht_nodig") };

// ClusterStrip is de kop van een firewallcluster: rol per node en de stand.
export function ClusterStrip({ c }: { c: OpnCluster }) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-slate-200 bg-white px-4 py-3 text-sm dark:border-slate-800 dark:bg-slate-900">
      <span className="font-semibold">{c.name}</span>
      <Badge tone={levelTone[c.level]}>{levelText[c.level]}</Badge>
      {c.environment && <Badge tone={c.environment === "prod" ? "red" : "slate"}>{c.environment}</Badge>}
      {c.nodes.map((n) => (
        <span key={n.node_id} className="inline-flex items-center gap-1.5">
          <span className={n.online ? "" : "text-slate-500 dark:text-slate-400 line-through"}>{n.hostname}</span>
          <Badge tone={n.role === "master" ? "green" : n.role === "backup" ? "blue" : n.role === "mixed" ? "red" : "slate"}>
            {roleLabel[n.role]}
          </Badge>
        </span>
      ))}
      <span className="text-slate-500">
        {c.nodes[0]?.facts.version ? tr("common.opnsense", { version: c.nodes[0].facts.version }) : ""}
        {c.ha ? tr("c.opnsense.bits.ha_met_carp_en_pfsync") : tr("c.opnsense.bits.losse_firewall")}
      </span>
    </div>
  );
}

export function JobBanner({ result }: { result: { kind: "success"; job: Job } | { kind: "error"; message: string } | null }) {
  if (!result) return null;
  return result.kind === "success" ? (
    <Alert kind="success">
      {tr("common.taak_gestart_2", { title: result.job.title })}{" "}
      <Link href={`/taken/detail?id=${result.job.id}`} className="underline">
        {tr("common.volgen")}</Link>
    </Alert>
  ) : (
    <Alert kind="error">{result.message}</Alert>
  );
}

// ChangeDialog toont wat er gaat gebeuren en start de wijziging veilig:
// voorcontrole, terugdraaitimer, proeven, bevestigen en sync.
export function ChangeDialog({
  nodeId,
  calls,
  restore,
  legacy,
  node,
  before,
  onClose,
  onDone,
}: {
  nodeId: string;
  calls: OpnCall[];
  // restore zet een revisie terug in plaats van calls.
  restore?: string;
  // legacy zijn velden zonder API, alleen op firewall node.
  legacy?: OpnLegacyEdit[];
  node?: string;
  // before toont oud → nieuw per veld.
  before?: ReactNode;
  onClose: () => void;
  onDone: (job: Job) => void;
}) {
  const [plan, setPlan] = useState<OpnPlan | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [within, setWithin] = useState("120");
  const [typed, setTyped] = useState("");
  const [code, setCode] = useState("");
  const viaOidc = useOidcSession();
  const change = useOpnChange(nodeId);
  useEffect(() => {
    let live = true;
    opnPlan(nodeId, calls, restore, legacy, node)
      .then((p) => live && setPlan(p))
      .catch((e) => live && setError(e instanceof Error ? e.message : tr("c.opnsense.bits.voorcontrole_mislukt")));
    return () => {
      live = false;
    };
  }, [nodeId, calls, restore, legacy, node]);
  const start = async () => {
    setError(null);
    try {
      const auth = plan?.prod ? authBody(code) : {};
      const job = await change.mutateAsync({
        calls,
        restore,
        legacy,
        node,
        confirm_within: Number(within),
        confirm: typed || undefined,
        ...auth,
      });
      onDone(job);
    } catch (e) {
      setError(e instanceof Error ? e.message : tr("c.opnsense.bits.starten_mislukt"));
    }
  };
  const ready = plan?.ok && (!plan.confirm || typed.trim() === plan.confirm) && (!plan.prod || viaOidc || code !== "");
  return (
    <Modal title={restore ? tr("c.opnsense.bits.revisie_terugzetten") : tr("c.opnsense.bits.wijziging_op_de_firewall")} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        {error && <Alert>{error}</Alert>}
        {!plan && !error && <p className="text-slate-500">{tr("common.voorcontrole_2")}</p>}
        {plan && (
          <>
            <div>
              <p className="font-medium">{tr("c.opnsense.bits.wat_er_verandert")}</p>
              <ul className="mt-1 list-disc pl-5">
                {plan.titles.map((t, i) => (
                  <li key={i}>{t}</li>
                ))}
              </ul>
              {before}
              {plan.apply && plan.apply.length > 0 && (
                <p className="mt-2 text-slate-500">{tr("c.opnsense.bits.daarna_opnieuw_geladen", { apply: plan.apply.join(", ") })}</p>
              )}
            </div>
            {!plan.ok ? (
              <Alert>{tr("c.opnsense.bits.kan_nu_niet")}{" "}{plan.why}</Alert>
            ) : (
              <ol className="list-decimal space-y-1 pl-5 text-slate-600 dark:text-slate-300">
                <li>
                  {tr("c.opnsense.bits.voorcontrole_op_en_een_herstelpunt", { cluster: plan.cluster })}{" "}{plan.master}.
                </li>
                <li>
                  {tr("c.opnsense.bits.toepassen_op")}{" "}{plan.master}{tr("c.opnsense.bits.de_firewall_zet_zelf_de")}</li>
                <li>
                  {tr("c.opnsense.bits.proeven_de_webinterface_en_de")}</li>
                <li>
                  {plan.each && plan.backups.length > 0
                    ? tr("c.opnsense.bits.bevestigen_en_daarna_hetzelfde_op", { backups: plan.backups.join(", ") })
                    : plan.backups.length > 0
                      ? tr("c.opnsense.bits.bevestigen_en_synchroniseren_naar_die", { backups: plan.backups.join(", ") })
                      : tr("c.opnsense.bits.bevestigen")}
                </li>
              </ol>
            )}
            {plan.level === "access" && (
              <Alert>
                {tr("c.opnsense.bits.deze_wijziging_kan_de_toegang")}</Alert>
            )}
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={tr("c.opnsense.bits.terugdraaien_zonder_bevestiging_na")} htmlFor="opn-within">
                <Select id="opn-within" value={within} onChange={(e) => setWithin(e.target.value)}>
                  <option value="60">{tr("c.opnsense.bits.n1_minuut")}</option>
                  <option value="120">{tr("c.opnsense.bits.n2_minuten")}</option>
                  <option value="300">{tr("c.opnsense.bits.n5_minuten")}</option>
                  <option value="600">{tr("c.opnsense.bits.n10_minuten")}</option>
                </Select>
              </Field>
              {plan.confirm && (
                <Field label={tr("c.opnsense.bits.tik_over", { confirm: plan.confirm })} htmlFor="opn-typed">
                  <Input id="opn-typed" value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" />
                </Field>
              )}
              {plan.prod && !viaOidc && (
                <Field
                  label={tr("c.opnsense.bits.code_van_je_tweestapsverificatie_of")}
                  htmlFor="opn-code"
                  hint={tr("c.opnsense.bits.deze_firewall_zit_in_een")}
                >
                  <Input
                    id="opn-code"
                    type="password"
                    value={code}
                    onChange={(e) => setCode(e.target.value)}
                    autoComplete="one-time-code"
                  />
                </Field>
              )}
            </div>
          </>
        )}
        <div className="flex gap-2">
          <Button onClick={start} disabled={!ready || change.isPending}>
            {change.isPending ? tr("common.bezig_3") : tr("c.opnsense.bits.veilig_toepassen")}
          </Button>
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
        </div>
      </div>
    </Modal>
  );
}

// ago zegt hoe lang geleden een tijd (in seconden) was.
export function ago(t: number) {
  const s = Math.max(0, Date.now() / 1000 - t);
  if (s < 90) return "zojuist";
  if (s < 5400) return tr("common.f.min_geleden", { n: Math.round(s / 60) });
  if (s < 129600) return tr("common.f.u_geleden", { n: Math.round(s / 3600) });
  return tr("common.f.d_geleden", { n: Math.round(s / 86400) });
}

// ActionDialog bevestigt een taak die geen configuratie wijzigt maar wel het
// verkeer raakt (onderhoudsmodus, failovertest, firmware): eventueel de
// naam van het cluster overtikken, en op prod een code of wachtwoord.
export function ActionDialog({
  title,
  children,
  confirm,
  prod,
  start,
  label,
  onClose,
  onDone,
}: {
  title: string;
  children: ReactNode;
  // confirm is wat je overtikt; leeg als het niet hoeft.
  confirm?: string;
  prod: boolean;
  start: (a: { confirm?: string; password?: string; totp_code?: string }) => Promise<Job>;
  label: string;
  onClose: () => void;
  onDone: (job: Job) => void;
}) {
  const [typed, setTyped] = useState("");
  const [code, setCode] = useState("");
  const viaOidc = useOidcSession();
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const ready = (!confirm || typed.trim() === confirm) && (!prod || viaOidc || code !== "") && !busy;
  return (
    <Modal title={title} onClose={onClose}>
      <div className="space-y-4 text-sm">
        {error && <Alert>{error}</Alert>}
        <div className="space-y-2 text-slate-600 dark:text-slate-300">{children}</div>
        {confirm && (
          <Field label={tr("c.opnsense.bits.tik_over", { confirm })} htmlFor="opn-act-typed">
            <Input id="opn-act-typed" value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" />
          </Field>
        )}
        {prod && !viaOidc && (
          <Field label={tr("c.opnsense.bits.code_van_je_tweestapsverificatie_of")} htmlFor="opn-act-code">
            <Input id="opn-act-code" type="password" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="one-time-code" />
          </Field>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={!ready}
            onClick={async () => {
              setBusy(true);
              setError(null);
              try {
                onDone(await start({ confirm: typed || undefined, ...(prod ? authBody(code) : {}) }));
              } catch (e) {
                setError(e instanceof Error ? e.message : tr("c.opnsense.bits.starten_mislukt"));
              } finally {
                setBusy(false);
              }
            }}
          >
            {label}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
