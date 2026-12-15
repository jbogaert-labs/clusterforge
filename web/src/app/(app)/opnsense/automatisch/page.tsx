"use client";

import Link from "next/link";
import { Suspense, useState } from "react";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionDialog, ago, ClusterStrip, JobBanner, OpnGate } from "@/components/opnsense/bits";
import { Tile as Win, TileGrid } from "@/components/Tiles";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useMe } from "@/lib/auth";
import {
  authBody,
  readNode,
  useOpnAuto,
  useOpnAutoApply,
  useOpnAutoSave,
  type OpnAutoItem,
  type OpnAutoMode,
  type OpnAutoSettings,
  type OpnCluster,
} from "@/lib/opnsense";
import type { Job } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

export default function OpnAutoPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.automatisch_2")}
        description={tr("p.opnsense.automatisch.clusterforge_kent_elke_node_elk")}
      />
      <Suspense>
        <OpnGate>{(c) => <Auto key={c.key} c={c} />}</OpnGate>
      </Suspense>
    </div>
  );
}

type Result = { kind: "success"; job: Job } | { kind: "error"; message: string } | null;

const kindLabel: Record<OpnAutoItem["kind"], string> = {
  alias: tr("p.opnsense.automatisch.alias"),
  dns: "DNS",
  dhcp: "DHCP",
};
const opLabel: Record<OpnAutoItem["op"], { text: string; tone: "green" | "blue" | "red" | "amber" }> = {
  add: { text: tr("common.nieuw_2"), tone: "green" },
  set: { text: tr("p.opnsense.automatisch.bijwerken"), tone: "blue" },
  del: { text: tr("common.weg"), tone: "red" },
  conflict: { text: "conflict", tone: "amber" },
};

function Auto({ c }: { c: OpnCluster }) {
  const node = readNode(c);
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const prod = c.environment === "prod";
  const a = useOpnAuto(node?.node_id);
  const [result, setResult] = useState<Result>(null);
  const [picked, setPicked] = useState<string[]>([]);
  const [apply, setApply] = useState<string[] | null>(null);
  const applyM = useOpnAutoApply(node?.node_id ?? "");
  const save = useOpnAutoSave(node?.node_id ?? "");
  const items = a.data?.items ?? [];
  const actionable = items.filter((i) => i.op !== "conflict");

  const toggleIgnore = async (key: string) => {
    if (!a.data) return;
    const s = a.data.settings;
    const ignored = s.ignored.includes(key) ? s.ignored.filter((k) => k !== key) : [...s.ignored, key];
    try {
      await save.mutateAsync({ ...s, ignored });
    } catch (e) {
      setResult({
        kind: "error",
        message: e instanceof Error ? e.message : tr("p.opnsense.automatisch.bewaren_mislukt"),
      });
    }
  };

  return (
    <div className="space-y-4">
      <ClusterStrip c={c} />
      <JobBanner result={result} />
      {a.isError && <Alert>{(a.error as Error).message}</Alert>}
      {a.data?.last_error && <Alert>{tr("p.opnsense.automatisch.laatste_automatische_ronde", { last_error: a.data.last_error })}</Alert>}
      {a.data?.notes.map((n) => (
        <Alert key={n} kind="info">
          {n}
        </Alert>
      ))}
      <TileGrid>
        <Win tall>
          {a.data ? (
            <Settings
              key={JSON.stringify(a.data.settings)}
              s={a.data.settings}
              domain={a.data.domain}
              prod={prod}
              admin={admin}
              id={node?.node_id ?? ""}
            />
          ) : (
            <Card title={tr("common.stand")}>
              <p className="text-sm text-slate-500">{tr("common.laden")}</p>
            </Card>
          )}
        </Win>
        <Win>
          <Card title={tr("p.opnsense.automatisch.wat_al_klopt")}>
            {!a.data ? (
              <p className="text-sm text-slate-500">{tr("common.laden")}</p>
            ) : (
              <ul className="space-y-1 text-sm">
                {(["alias", "dns", "dhcp"] as const).map((k) => (
                  <li key={k} className="flex justify-between">
                    <span>{kindLabel[k]}</span>
                    <span className="text-slate-500">
                      {tr("p.opnsense.automatisch.in_orde_voorstellen", { v: a.data.in_order[k] ?? 0, count: items.filter((i) => i.kind === k && !i.ignored).length })}</span>
                  </li>
                ))}
                <li className="pt-2 text-xs text-slate-500">
                  {tr("p.opnsense.automatisch.gelezen_op", { firewall: a.data.firewall || "–" })}{a.data.last_run && tr("p.opnsense.automatisch.laatste_ronde", { v: ago(Math.floor(new Date(a.data.last_run).getTime() / 1000)) })}
                  {a.data.last_job && (
                    <>
                      {" · "}
                      <Link className="underline" href={`/taken/detail?id=${a.data.last_job}`}>
                        {tr("p.opnsense.automatisch.laatste_wijziging")}</Link>
                    </>
                  )}
                </li>
              </ul>
            )}
          </Card>
        </Win>
        <Win wide tall>
          <Card title={tr("common.f.voorstellen_titel") + (a.data ? ` · ${items.length}` : "")}>
            {!a.data ? (
              <p className="text-sm text-slate-500">{tr("common.laden")}</p>
            ) : items.length === 0 ? (
              <p className="text-sm text-slate-500">{tr("p.opnsense.automatisch.alles_klopt_er_is_niets")}</p>
            ) : (
              <div className="space-y-3">
                {admin && (
                  <div className="flex flex-wrap items-center gap-2 text-sm">
                    <Button disabled={a.data.pending === 0} onClick={() => setApply([])}>
                      {tr("p.opnsense.automatisch.alles_toepassen", { pending: a.data.pending })}</Button>
                    <Button variant="secondary" disabled={picked.length === 0} onClick={() => setApply(picked)}>
                      {tr("common.gekozen_toepassen", { count: picked.length })}</Button>
                    <span className="text-slate-500">
                      {tr("p.opnsense.automatisch.genegeerde_voorstellen_en_het_weghalen")}</span>
                  </div>
                )}
                <div className="max-h-[36rem] overflow-auto">
                  <table className={tableClass}>
                    <thead>
                      <tr>
                        {admin && <th className={thClass} />}
                        <th className={thClass}>{tr("common.soort")}</th>
                        <th className={thClass}>{tr("common.wat")}</th>
                        <th className={thClass}>{tr("common.uitleg")}</th>
                        {admin && <th className={thClass} />}
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                      {items.map((it) => (
                        <tr key={it.key} className={it.ignored ? "opacity-50" : ""}>
                          {admin && (
                            <td className={tdClass}>
                              {it.op !== "conflict" && (
                                <input
                                  type="checkbox"
                                  aria-label={tr("common.kies", { title: it.title })}
                                  checked={picked.includes(it.key)}
                                  onChange={(e) => setPicked((p) => (e.target.checked ? [...p, it.key] : p.filter((k) => k !== it.key)))}
                                />
                              )}
                            </td>
                          )}
                          <td className={`${tdClass} whitespace-nowrap`}>
                            {kindLabel[it.kind]} <Badge tone={opLabel[it.op].tone}>{opLabel[it.op].text}</Badge>
                          </td>
                          <td className={tdClass}>
                            {it.title}
                            {it.manual && <span className="ml-1 text-xs text-slate-500">{tr("p.opnsense.automatisch.alleen_met_de_hand")}</span>}
                          </td>
                          <td className={`${tdClass} text-xs text-slate-500`}>{it.detail}</td>
                          {admin && (
                            <td className={`${tdClass} text-right`}>
                              <button type="button" className="text-xs text-slate-500 underline" onClick={() => toggleIgnore(it.key)}>
                                {it.ignored ? tr("common.niet_meer_negeren") : tr("p.opnsense.automatisch.negeren")}
                              </button>
                            </td>
                          )}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                {actionable.length === 0 && <p className="text-sm text-slate-500">{tr("p.opnsense.automatisch.alleen_conflicten_die_past_clusterforge")}</p>}
              </div>
            )}
          </Card>
        </Win>
      </TileGrid>
      {apply !== null && a.data && (
        <ActionDialog
          title={tr("p.opnsense.automatisch.voorstellen_toepassen")}
          prod={prod}
          label={tr("common.toepassen")}
          start={(b) => applyM.mutateAsync({ keys: apply, ...b })}
          onClose={() => setApply(null)}
          onDone={(j) => {
            setApply(null);
            setPicked([]);
            setResult({ kind: "success", job: j });
          }}
        >
          <p>
            {apply.length > 0 ? tr("p.opnsense.automatisch.n_gekozen_voorstellen", { count: apply.length }) : tr("common.f.n_voorstellen", { count: a.data.pending })} {" "}{tr("p.opnsense.automatisch.gaan_als_een_wijziging_naar")}{" "}
            {tr("p.opnsense.automatisch.met_herstelpunt_terugdraaitimer_en_proev", { firewall: a.data.firewall })}</p>
        </ActionDialog>
      )}
    </div>
  );
}

function Settings({ s, domain, prod, admin, id }: { s: OpnAutoSettings; domain: string; prod: boolean; admin: boolean; id: string }) {
  const [v, setV] = useState(s);
  const [code, setCode] = useState("");
  const [msg, setMsg] = useState<{ kind: "ok" | "error"; text: string } | null>(null);
  const save = useOpnAutoSave(id);
  const toManaged = (["aliases", "dns", "dhcp"] as const).some((k) => v[k] === "beheerd" && s[k] !== "beheerd");
  const needCode = prod && toManaged;
  const changed = JSON.stringify(v) !== JSON.stringify(s);
  const row = (k: "aliases" | "dns" | "dhcp", label: string) => (
    <Field label={label} htmlFor={`auto-${k}`}>
      <Select id={`auto-${k}`} value={v[k]} disabled={!admin} onChange={(e) => setV({ ...v, [k]: e.target.value as OpnAutoMode })}>
        <option value="uit">{tr("common.uit_2")}</option>
        <option value="voorbeeld">{tr("p.opnsense.automatisch.voorbeeld_alleen_voorstellen")}</option>
        <option value="beheerd">{tr("p.opnsense.automatisch.beheerd_zelf_toepassen")}</option>
      </Select>
    </Field>
  );
  return (
    <Card title={tr("common.stand")}>
      <form
        className="space-y-3 text-sm"
        onSubmit={async (e) => {
          e.preventDefault();
          setMsg(null);
          try {
            await save.mutateAsync({
              ...v,
              ...(needCode ? authBody(code) : {}),
            });
            setCode("");
            setMsg({ kind: "ok", text: tr("p.opnsense.automatisch.bewaard") });
          } catch (err) {
            setMsg({
              kind: "error",
              text: err instanceof Error ? err.message : tr("p.opnsense.automatisch.bewaren_mislukt"),
            });
          }
        }}
      >
        {msg && <Alert kind={msg.kind === "ok" ? "success" : "error"}>{msg.text}</Alert>}
        {row("aliases", tr("p.opnsense.automatisch.aliassen_cf_nodes_cf_vips"))}
        {row("dns", tr("p.opnsense.automatisch.dns_overrides_in_unbound_node"))}
        {row("dhcp", tr("p.opnsense.automatisch.dhcp_reservaties_in_kea_of"))}
        <Field label={tr("p.opnsense.automatisch.domein_van_de_dns_overrides")} htmlFor="auto-domain">
          <Input
            id="auto-domain"
            value={v.domain}
            placeholder={domain}
            disabled={!admin}
            onChange={(e) => setV({ ...v, domain: e.target.value })}
          />
        </Field>
        {needCode && (
          <Field label={tr("p.opnsense.automatisch.code_van_je_tweestapsverificatie_of")} htmlFor="auto-code">
            <Input id="auto-code" type="password" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="one-time-code" />
          </Field>
        )}
        {admin && (
          <div className="flex justify-end">
            <Button type="submit" disabled={!changed || save.isPending || (needCode && code === "")}>
              {tr("common.bewaren_2")}</Button>
          </div>
        )}
      </form>
    </Card>
  );
}
