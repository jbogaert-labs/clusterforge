"use client";

import { useOidcSession } from "@/lib/auth";
import Link from "next/link";
import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Alert, Badge, Button, Card, Input } from "@/components/ui";
import { copyText } from "@/lib/clipboard";
import { call } from "@/lib/replace";
import { QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { specSources, useSpecHistory, type SpecRevision } from "@/lib/deploy";
import { CommitLink } from "@/components/gitops/bits";
import { SpecEditDialog } from "@/components/inventory/SpecEdit";
import type { ClusterDetail } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" });
const none = <span className="text-slate-500 dark:text-slate-400">–</span>;

// SpecCard toont de gewenste staat van een cluster uit een template: de
// templateversie, de parameters, wat er niet klopt en elke revisie. Een
// beheerder wijzigt hier de spec van een cluster dat geen Git volgt.
export function SpecCard({ cluster, isAdmin }: { cluster: ClusterDetail; isAdmin: boolean }) {
  const clusterId = cluster.id;
  const q = useSpecHistory(clusterId);
  const h = q.data;
  const [editing, setEditing] = useState(false);
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span className="flex flex-wrap items-center gap-2">
            {tr("c.inventory.speccard.specificatie")}{h && h.revision > 0 && <span className="text-sm font-normal text-slate-500">{tr("common.revisie", { revision: h.revision })}</span>}
          </span>
          {isAdmin && h?.template && !cluster.git_managed && (
            <Button variant="secondary" onClick={() => setEditing(true)}>
              {tr("common.wijzigen_3")}</Button>
          )}
        </span>
      }
    >
      {editing && <SpecEditDialog cluster={cluster} onClose={() => setEditing(false)} />}
      <QueryState q={q}>
        {h && !h.template && <p className="text-sm text-slate-500">{tr("c.inventory.speccard.dit_cluster_komt_niet_uit")}</p>}
        {h && h.template && (
          <div className="space-y-5">
            <p className="flex flex-wrap items-center gap-2 text-sm">
              <Link href="/templates" className="font-medium text-brand-700 hover:underline dark:text-sky-300">
                {h.template.name}
              </Link>
              <span>{h.template.version}</span>
              {!h.template.available && <Badge tone="red">{tr("c.inventory.speccard.niet_in_deze_server")}</Badge>}
              {h.template.available && h.template.latest && h.template.latest !== h.template.version && (
                <Badge tone="amber">{tr("c.inventory.speccard.nieuwer", { latest: h.template.latest })}</Badge>
              )}
            </p>

            {h.notes.length > 0 && (
              <ul className="space-y-1 rounded border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
                {h.notes.map((n) => (
                  <li key={n}>{n}</li>
                ))}
              </ul>
            )}

            {h.params.length > 0 && (
              <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[12rem_1fr]">
                {h.params.map((p) => (
                  <div key={p.name} className="contents">
                    <dt className="text-slate-500">{p.label}</dt>
                    <dd>
                      {p.secret ? (
                        isAdmin ? (
                          <RevealParam clusterId={clusterId} name={p.name} />
                        ) : (
                          <span className="text-slate-500">{tr("c.inventory.speccard.versleuteld_opgeslagen")}</span>
                        )
                      ) : p.value === null ? none : <code className="text-xs">{p.value}</code>}
                    </dd>
                  </div>
                ))}
              </dl>
            )}

            <div>
              <h3 className="mb-2 text-sm font-medium">{tr("c.inventory.speccard.historie")}</h3>
              {h.items.length === 0 ? (
                <p className="text-sm text-slate-500">{tr("c.inventory.speccard.nog_geen_revisies")}</p>
              ) : (
                <div className="overflow-x-auto">
                  <table className={`${tableClass} min-w-[40rem]`}>
                    <thead className="border-b border-slate-200 dark:border-slate-800">
                      <tr>
                        <th className={thClass}>{tr("c.inventory.speccard.revisie")}</th>
                        <th className={thClass}>{tr("common.wanneer")}</th>
                        <th className={thClass}>{tr("common.door")}</th>
                        <th className={thClass}>{tr("common.bron")}</th>
                        <th className={thClass}>{tr("c.inventory.speccard.wat_veranderde")}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                      {h.items.map((r, i) => (
                        <tr key={r.revision}>
                          <td className={tdClass}>{r.revision}</td>
                          <td className={`${tdClass} whitespace-nowrap`}>{timeFmt.format(new Date(r.created_at))}</td>
                          <td className={tdClass}>
                            {r.created_by ? <span className={r.created_by.deleted ? "text-slate-500 line-through" : undefined}>{r.created_by.name}</span> : none}
                          </td>
                          <td className={tdClass}>
                            {specSources[r.source]}
                            {r.commit_sha && (
                              <>
                                {" · "}
                                <CommitLink sha={r.commit_sha} url={r.commit_url || undefined} />
                              </>
                            )}
                          </td>
                          <td className={tdClass}>
                            <Changes r={r} first={i === h.items.length - 1} />
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </div>
        )}
      </QueryState>
    </Card>
  );
}

function Changes({ r, first }: { r: SpecRevision; first: boolean }) {
  if (first) {
    return (
      <span>
        {tr("c.inventory.speccard.uitgerold_uit", { template: r.template, template_version: r.template_version })}{r.nodes.length > 0 && <> {" "}{tr("c.inventory.speccard.met", { nodes: r.nodes.join(", ") })}</>}
      </span>
    );
  }
  if (r.changes.length === 0) return <span className="text-slate-500">{tr("c.inventory.speccard.niets_veranderd")}</span>;
  return (
    <ul className="space-y-0.5">
      {r.changes.map((c) => (
        <li key={c.label}>
          {c.label}{" "}
          {c.from === "" ? (
            <>
              {tr("c.inventory.speccard.gezet_op")}{" "}<code className="text-xs">{c.to}</code>
            </>
          ) : c.to === "" ? (
            <>
              {tr("c.inventory.speccard.weggehaald_was")}{" "}<code className="text-xs">{c.from}</code>)
            </>
          ) : (
            <>
              {tr("common.van")}{" "}<code className="text-xs">{c.from}</code> {" "}{tr("c.inventory.speccard.naar")}{" "}<code className="text-xs">{c.to}</code>
            </>
          )}
        </li>
      ))}
    </ul>
  );
}

// RevealParam toont een versleutelde parameter (fase 48, 4.4), zoals het
// beheerderswachtwoord van de RustDesk-API: pas na je code (of je
// wachtwoord zonder tweestapsverificatie), en het komt in het logboek.
function RevealParam({ clusterId, name }: { clusterId: string; name: string }) {
  const [asking, setAsking] = useState(false);
  const [code, setCode] = useState("");
  const viaOidc = useOidcSession();
  const [value, setValue] = useState<string | null>(null);
  const reveal = useMutation({
    mutationFn: () =>
      call<{ name: string; value: string }>(
        "POST",
        `/clusters/${clusterId}/params/reveal`,
        /^\d{6}$/.test(code) ? { name, password: code, totp_code: code } : { name, password: code },
      ),
    onSuccess: (r) => {
      setValue(r.value);
      setAsking(false);
      setCode("");
    },
  });
  if (value !== null) {
    return (
      <span className="flex flex-wrap items-center gap-2">
        <code className="break-all text-xs">{value}</code>
        <Button variant="ghost" onClick={() => void copyText(value)}>
          {tr("common.kopieren")}</Button>
        <Button variant="ghost" onClick={() => setValue(null)}>
          {tr("common.verbergen")}</Button>
      </span>
    );
  }
  if (!asking) {
    return (
      <span className="flex flex-wrap items-center gap-2">
        <span className="text-slate-500">{tr("c.inventory.speccard.versleuteld_opgeslagen")}</span>
        <Button variant="secondary" onClick={() => setAsking(true)}>
          {tr("c.inventory.speccard.tonen")}</Button>
      </span>
    );
  }
  return (
    <div className="space-y-1">
      <form
        className="flex flex-wrap gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          reveal.mutate();
        }}
      >
        {!viaOidc && (
          <Input
            type="password"
            autoComplete="off"
            className="w-48"
            placeholder={tr("common.code_of_wachtwoord")}
            value={code}
            onChange={(e) => setCode(e.target.value)}
            autoFocus
          />
        )}
        <Button type="submit" disabled={reveal.isPending || (!viaOidc && code === "")}>
          {tr("common.tonen")}</Button>
        <Button variant="ghost" type="button" onClick={() => setAsking(false)}>
          {tr("common.annuleren")}</Button>
      </form>
      <p className="text-xs text-slate-500">{tr("c.inventory.speccard.tonen_vraagt_je_code_van")}</p>
      {reveal.error && <Alert>{reveal.error.message}</Alert>}
    </div>
  );
}
