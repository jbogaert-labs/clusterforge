"use client";

import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Modal } from "@/components/Modal";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Textarea, cx } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { useDeleteScope, useSaveScope, useSecurityScopes, type SecurityScope } from "@/lib/security";
import { tr, fmtLocale } from "@/lib/tr";

// Eigen scopes (fase 27): de netwerken die van jou zijn. Scans gaan later
// alleen naar adressen hierbinnen.

export default function ScopesPage() {
  const scopes = useSecurityScopes();
  const isAdmin = useIsAdmin();
  const [edit, setEdit] = useState<SecurityScope | "new" | null>(null);
  const remove = useDeleteScope();
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.kwetsbaarheden.scopes.eigen_scopes")}
        description={tr("p.kwetsbaarheden.scopes.de_netwerken_en_adressen_die")}
        actions={isAdmin && <Button onClick={() => setEdit("new")}>{tr("p.kwetsbaarheden.scopes.scope_toevoegen")}</Button>}
      />
      {scopes.isError && <Alert>{tr("p.kwetsbaarheden.scopes.scopes_laden_mislukte")}</Alert>}
      {scopes.data && scopes.data.items.length === 0 && (
        <Alert kind="info">
          {tr("p.kwetsbaarheden.scopes.nog_geen_scopes_voeg_je")}</Alert>
      )}
      {scopes.data && scopes.data.items.length > 0 && (
        <Card>
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.naam")}</th>
                  <th className={thClass}>{tr("p.kwetsbaarheden.scopes.netwerken")}</th>
                  <th className={thClass}>{tr("p.kwetsbaarheden.scopes.uitgesloten")}</th>
                  <th className={thClass}>{tr("p.kwetsbaarheden.scopes.adressen")}</th>
                  <th className={thClass}>{tr("p.kwetsbaarheden.scopes.gewijzigd")}</th>
                  <th className={thClass} />
                </tr>
              </thead>
              <tbody>
                {scopes.data.items.map((s) => (
                  <tr key={s.id} className="border-t border-slate-100 dark:border-slate-800">
                    <td className={tdClass}>
                      <div className="font-medium">{s.name}</div>
                      {s.description && <div className="text-xs text-slate-500">{s.description}</div>}
                      {s.public && (
                        <div className="mt-1" title={s.public_note}>
                          <Badge tone="amber">{tr("p.kwetsbaarheden.scopes.publiek_adres")}</Badge>
                        </div>
                      )}
                    </td>
                    <td className={cx(tdClass, "font-mono text-xs")}>{s.cidrs.join(", ")}</td>
                    <td className={cx(tdClass, "font-mono text-xs")}>{s.exclude.join(", ") || "–"}</td>
                    <td className={cx(tdClass, "tabular-nums")}>{s.addresses.toLocaleString(fmtLocale())}</td>
                    <td className={tdClass}>{ago(s.updated_at)}</td>
                    <td className={cx(tdClass, "whitespace-nowrap text-right")}>
                      {isAdmin && (
                        <div className="flex justify-end gap-2">
                          <Button variant="secondary" onClick={() => setEdit(s)}>
                            {tr("common.wijzigen")}</Button>
                          <Button
                            variant="secondary-danger"
                            onClick={async () => {
                              if (
                                await askConfirm(tr("p.kwetsbaarheden.scopes.geplande_scans_op_deze_netwerken"), {
                                  title: tr("p.kwetsbaarheden.scopes.scope_verwijderen", { name: s.name }),
                                  confirmLabel: tr("common.verwijderen"),
                                  danger: true,
                                })
                              )
                                remove.mutate(s.id);
                            }}
                          >
                            {tr("common.verwijderen")}</Button>
                        </div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      )}
      {edit && scopes.data && <ScopeForm scope={edit === "new" ? null : edit} confirmText={scopes.data.confirm_text} onClose={() => setEdit(null)} />}
      {remove.isError && <Alert>{tr("p.kwetsbaarheden.scopes.verwijderen_mislukte")}</Alert>}
    </div>
  );
}

const lines = (s: string) =>
  s
    .split(/[\s,;]+/)
    .map((x) => x.trim())
    .filter(Boolean);

function ScopeForm({ scope, confirmText, onClose }: { scope: SecurityScope | null; confirmText: string; onClose: () => void }) {
  const save = useSaveScope();
  const [name, setName] = useState(scope?.name ?? "");
  const [description, setDescription] = useState(scope?.description ?? "");
  const [cidrs, setCidrs] = useState(scope?.cidrs.join("\n") ?? "");
  const [exclude, setExclude] = useState(scope?.exclude.join("\n") ?? "");
  const [confirm, setConfirm] = useState(scope?.public ? confirmText : "");
  const [note, setNote] = useState(scope?.public_note ?? "");
  const submit = () =>
    save.mutate(
      {
        id: scope?.id,
        body: {
          name,
          description,
          cidrs: lines(cidrs),
          exclude: lines(exclude),
          public_confirm: confirm,
          public_note: note,
        },
      },
      { onSuccess: onClose },
    );
  return (
    <Modal title={scope ? tr("p.kwetsbaarheden.scopes.scope", { name: scope.name }) : tr("p.kwetsbaarheden.scopes.nieuwe_scope")} onClose={onClose} wide>
      <div className="space-y-3">
        <Field label={tr("common.naam")} htmlFor="scope-naam">
          <Input id="scope-naam" value={name} onChange={(e) => setName(e.target.value)} maxLength={60} placeholder={tr("p.kwetsbaarheden.scopes.servers_vlan_10")} />
        </Field>
        <Field label={tr("common.omschrijving")} htmlFor="scope-omschrijving">
          <Input id="scope-omschrijving" value={description} onChange={(e) => setDescription(e.target.value)} maxLength={300} />
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("p.kwetsbaarheden.scopes.netwerken_en_adressen")} htmlFor="scope-cidrs" hint={tr("p.kwetsbaarheden.scopes.een_per_regel_zoals_192")}>
            <Textarea id="scope-cidrs" rows={5} value={cidrs} onChange={(e) => setCidrs(e.target.value)} className="font-mono" />
          </Field>
          <Field label={tr("p.kwetsbaarheden.scopes.uitsluiten")} htmlFor="scope-exclude" hint={tr("p.kwetsbaarheden.scopes.adressen_die_nooit_gescand_worden")}>
            <Textarea id="scope-exclude" rows={5} value={exclude} onChange={(e) => setExclude(e.target.value)} className="font-mono" />
          </Field>
        </div>
        <details className="rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700" open={scope?.public}>
          <summary className="cursor-pointer font-medium">{tr("p.kwetsbaarheden.scopes.publiek_adres_alleen_als_het")}</summary>
          <p className="mt-2 text-slate-500">
            {tr("p.kwetsbaarheden.scopes.een_adres_buiten_de_prive")}{" "}
            <span className="font-mono font-semibold">{confirmText}</span> {" "}{tr("p.kwetsbaarheden.scopes.over_en_schrijf_waarom")}</p>
          <div className="mt-2 grid gap-2 sm:grid-cols-2">
            <Field label={tr("p.kwetsbaarheden.scopes.bevestiging")} htmlFor="scope-confirm">
              <Input id="scope-confirm" value={confirm} onChange={(e) => setConfirm(e.target.value)} />
            </Field>
            <Field label={tr("p.kwetsbaarheden.scopes.waarom_is_dit_van_jou")} htmlFor="scope-note">
              <Input id="scope-note" value={note} onChange={(e) => setNote(e.target.value)} maxLength={300} />
            </Field>
          </div>
        </details>
        {save.isError && <Alert>{save.error instanceof Error ? save.error.message : String(save.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button onClick={submit} disabled={save.isPending || !name.trim() || lines(cidrs).length === 0}>
            {tr("common.bewaren_2")}</Button>
        </div>
      </div>
    </Modal>
  );
}
