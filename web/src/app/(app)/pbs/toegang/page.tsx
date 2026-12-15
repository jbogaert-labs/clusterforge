"use client";

import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { CallForm, PbsGate, usePbsRunner, when } from "@/components/pbs/bits";
import { ActionMenu, TypedConfirm } from "@/components/pve/bits";
import { Tile as Win, TileGrid } from "@/components/Tiles";
import { Alert, Badge, Button, Card, cx, Field, Input, PageHeader } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { pbsCreateToken, usePbsGet, type PbsServer } from "@/lib/pbs";
import { useQueryClient } from "@tanstack/react-query";
import { tr } from "@/lib/tr";

export default function PbsAccessPage() {
  const isAdmin = useIsAdmin();
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.pbs.toegang.toegang")}
        description={tr("p.pbs.toegang.gebruikers_api_tokens_en_rechten")}
      />
      {!isAdmin ? (
        <Alert kind="info">{tr("p.pbs.toegang.alleen_een_beheerder_ziet_gebruikers")}</Alert>
      ) : (
        <Suspense>
          <PbsGate>
            {(s) => (
              <TileGrid key={s.node_id}>
                <Win wide>
                  <UsersCard srv={s} />
                </Win>
                <Win wide>
                  <AclCard srv={s} />
                </Win>
              </TileGrid>
            )}
          </PbsGate>
        </Suspense>
      )}
    </div>
  );
}

type Token = { tokenid: string; enable?: boolean; expire?: number; comment?: string };
type User = { userid: string; enable?: boolean; expire?: number; firstname?: string; lastname?: string; email?: string; comment?: string; tokens?: Token[] };

function UsersCard({ srv }: { srv: PbsServer }) {
  const id = srv.node_id;
  const q = usePbsGet<User[]>(id, "/access/users", { params: { "include_tokens": "1" }, refetch: 60_000 });
  const { run, pending, banner } = usePbsRunner(id);
  const [dialog, setDialog] = useState<{ kind: "create" } | { kind: "edit" | "password" | "delete" | "token"; u: User; regen?: string } | null>(null);
  return (
    <Card title={tr("p.pbs.toegang.gebruikers_en_tokens")}>
      <div className="space-y-3">
        {banner}
        <div className="flex justify-end">
          <Button variant="secondary" onClick={() => setDialog({ kind: "create" })}>
            {tr("p.pbs.toegang.gebruiker_toevoegen")}</Button>
        </div>
        <QueryState q={q}>
          {(q.data ?? []).length === 0 ? (
            <Empty>{tr("p.pbs.toegang.geen_gebruikers")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.gebruiker")}</th>
                    <th className={thClass}>{tr("p.pbs.toegang.tokens")}</th>
                    <th className={cx(thClass, "hidden md:table-cell")}>{tr("p.pbs.toegang.vervalt")}</th>
                    <th className={thClass} />
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((u) => (
                    <tr key={u.userid}>
                      <td className={tdClass}>
                        <span className="font-medium">{u.userid}</span>
                        {u.enable === false && (
                          <span className="ml-2">
                            <Badge tone="amber">{tr("common.uit")}</Badge>
                          </span>
                        )}
                        {(u.comment || u.email) && <span className="block text-xs text-slate-500">{[u.comment, u.email].filter(Boolean).join(" · ")}</span>}
                      </td>
                      <td className={tdClass}>
                        <ul className="space-y-1">
                          {(u.tokens ?? []).map((t) => (
                            <li key={t.tokenid} className="flex items-center gap-2 text-sm">
                              <span className="font-mono text-xs">{t.tokenid.split("!")[1] ?? t.tokenid}</span>
                              {t.enable === false && <Badge tone="amber">{tr("common.uit")}</Badge>}
                              <ActionMenu
                                disabled={pending}
                                items={[
                                  {
                                    label: tr("p.pbs.toegang.nieuw_geheim"),
                                    onClick: () => setDialog({ kind: "token", u, regen: t.tokenid }),
                                  },
                                  {
                                    label: tr("common.verwijderen"),
                                    danger: true,
                                    onClick: async () => {
                                      if (await askConfirm(tr("p.pbs.toegang.token_verwijderen_wat_het_gebruikt", { tokenid: t.tokenid }), { danger: true, confirmLabel: tr("common.verwijderen") }))
                                        void run({ method: "delete", path: `/access/users/${u.userid}/token/${t.tokenid.split("!")[1]}` });
                                    },
                                  },
                                ]}
                              />
                            </li>
                          ))}
                        </ul>
                      </td>
                      <td className={cx(tdClass, "hidden text-slate-500 md:table-cell")}>{u.expire ? when(u.expire) : tr("common.nooit")}</td>
                      <td className={cx(tdClass, "text-right")}>
                        <ActionMenu
                          disabled={pending}
                          items={[
                            { label: tr("p.pbs.toegang.token_maken"), onClick: () => setDialog({ kind: "token", u }) },
                            { label: tr("common.wijzigen_3"), onClick: () => setDialog({ kind: "edit", u }) },
                            ...(u.userid.endsWith("@pbs") ? [{ label: tr("p.pbs.toegang.wachtwoord"), onClick: () => setDialog({ kind: "password", u }) }] : []),
                            ...(u.userid === "root@pam" ? [] : [{ label: tr("p.pbs.toegang.verwijderen"), danger: true, onClick: () => setDialog({ kind: "delete", u }) }]),
                          ]}
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </div>
      {dialog?.kind === "create" && (
        <CallForm
          id={id}
          title={tr("p.pbs.toegang.gebruiker_toevoegen")}
          intro={tr("p.pbs.toegang.een_gebruiker_van_pbs_zelf")}
          fields={[
            { key: "userid", label: tr("common.gebruiker"), required: true, placeholder: "backup@pbs" },
            { key: "password", label: tr("p.pbs.toegang.wachtwoord_alleen_pbs"), type: "password" },
            { key: "email", label: tr("p.pbs.toegang.e_mail") },
            { key: "comment", label: tr("common.omschrijving") },
          ]}
          method="create"
          path="/access/users"
          submitLabel={tr("common.toevoegen")}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "edit" && (
        <CallForm
          id={id}
          title={tr("common.f.wijzigen", { name: dialog.u.userid })}
          fields={[
            { key: "enable", label: tr("common.aan"), type: "checkbox" },
            { key: "firstname", label: tr("p.pbs.toegang.voornaam") },
            { key: "lastname", label: tr("p.pbs.toegang.achternaam") },
            { key: "email", label: tr("p.pbs.toegang.e_mail") },
            { key: "comment", label: tr("common.omschrijving") },
          ]}
          initial={{
            enable: dialog.u.enable === false ? "0" : "1",
            firstname: dialog.u.firstname ?? "",
            lastname: dialog.u.lastname ?? "",
            email: dialog.u.email ?? "",
            comment: dialog.u.comment ?? "",
          }}
          method="set"
          path={`/access/users/${dialog.u.userid}`}
          submitLabel={tr("common.opslaan")}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "password" && (
        <CallForm
          id={id}
          title={tr("p.pbs.toegang.wachtwoord_van", { userid: dialog.u.userid })}
          fields={[{ key: "password", label: tr("common.nieuw_wachtwoord"), type: "password", required: true, hint: tr("p.pbs.toegang.minstens_8_tekens_gaat_versleuteld") }]}
          method="set"
          path="/access/password"
          onlyChanged={false}
          fixed={{ userid: dialog.u.userid }}
          submitLabel={tr("common.wijzigen")}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "delete" && (
        <TypedConfirm
          title={tr("p.pbs.toegang.verwijderen_2", { userid: dialog.u.userid })}
          expect={dialog.u.userid}
          confirmLabel={tr("common.verwijderen")}
          pending={pending}
          onClose={() => setDialog(null)}
          onConfirm={(typed) => {
            void run({ method: "delete", path: `/access/users/${dialog.u.userid}`, confirm: typed });
            setDialog(null);
          }}
        >
          <p>{tr("p.pbs.toegang.de_gebruiker_en_zijn_tokens")}</p>
        </TypedConfirm>
      )}
      {dialog?.kind === "token" && <TokenDialog id={id} user={dialog.u} regen={dialog.regen ?? ""} onClose={() => setDialog(null)} />}
    </Card>
  );
}

function TokenDialog({ id, user, regen, onClose }: { id: string; user: User; regen: string; onClose: () => void }) {
  const [name, setName] = useState(regen ? (regen.split("!")[1] ?? "") : "");
  const [comment, setComment] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [made, setMade] = useState<{ full_tokenid: string; value: string } | null>(null);
  const qc = useQueryClient();
  const make = async () => {
    setBusy(true);
    setErr("");
    try {
      setMade(await pbsCreateToken(id, { userid: user.userid, tokenid: name.trim(), comment: comment.trim() || undefined, regenerate: !!regen }));
      void qc.invalidateQueries({ queryKey: ["pbs", id] });
    } catch (e) {
      setErr(e instanceof Error ? e.message : tr("common.mislukt_2"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal title={regen ? tr("p.pbs.toegang.nieuw_geheim_voor", { regen }) : tr("p.pbs.toegang.token_voor", { userid: user.userid })} onClose={onClose}>
      <div className="space-y-3 text-sm">
        {err && <Alert>{err}</Alert>}
        {made ? (
          <>
            <Alert kind="success">{tr("p.pbs.toegang.het_token_is_gemaakt_kopieer")}</Alert>
            <Field label={tr("common.token")} htmlFor="tok-id">
              <Input id="tok-id" readOnly value={made.full_tokenid} onFocus={(e) => e.target.select()} />
            </Field>
            <Field label={tr("p.pbs.toegang.geheim")} htmlFor="tok-val">
              <Input id="tok-val" readOnly value={made.value} onFocus={(e) => e.target.select()} className="font-mono" />
            </Field>
            <p className="text-slate-500">{tr("p.pbs.toegang.een_nieuw_token_heeft_geen")}</p>
          </>
        ) : (
          <>
            {!regen && (
              <>
                <Field label={tr("common.naam")} htmlFor="tok-name">
                  <Input id="tok-name" value={name} onChange={(e) => setName(e.target.value)} placeholder={tr("p.pbs.toegang.pve")} />
                </Field>
                <Field label={tr("common.omschrijving")} htmlFor="tok-c">
                  <Input id="tok-c" value={comment} onChange={(e) => setComment(e.target.value)} />
                </Field>
              </>
            )}
            {regen && <p>{tr("p.pbs.toegang.het_oude_geheim_werkt_meteen")}</p>}
          </>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {made ? tr("common.sluiten") : tr("common.annuleren")}
          </Button>
          {!made && (
            <Button disabled={busy || !name.trim()} onClick={() => void make()}>
              {regen ? tr("p.pbs.toegang.nieuw_geheim") : tr("common.maken")}
            </Button>
          )}
        </div>
      </div>
    </Modal>
  );
}

type Acl = { path: string; ugid: string; ugid_type?: string; roleid: string; propagate?: boolean };

const roles = [
  tr("p.pbs.toegang.admin"),
  tr("p.pbs.toegang.audit"),
  "DatastoreAdmin",
  "DatastoreAudit",
  "DatastoreBackup",
  "DatastorePowerUser",
  "DatastoreReader",
  "RemoteAdmin",
  "RemoteAudit",
  "RemoteSyncOperator",
  "RemoteSyncPushOperator",
  "TapeAdmin",
  "TapeAudit",
  "TapeOperator",
  "TapeReader",
  "NoAccess",
];

function AclCard({ srv }: { srv: PbsServer }) {
  const id = srv.node_id;
  const q = usePbsGet<Acl[]>(id, "/access/acl", { refetch: 60_000 });
  const { run, pending, banner } = usePbsRunner(id);
  const [open, setOpen] = useState(false);
  return (
    <Card title={tr("common.rechten")}>
      <div className="space-y-3">
        <p className="text-sm text-slate-500">
          {tr("p.pbs.toegang.wie_wat_mag_per_pad")}</p>
        {banner}
        <div className="flex justify-end">
          <Button variant="secondary" onClick={() => setOpen(true)}>
            {tr("p.pbs.toegang.recht_geven")}</Button>
        </div>
        <QueryState q={q}>
          {(q.data ?? []).length === 0 ? (
            <Empty>{tr("p.pbs.toegang.geen_rechten_buiten_root_pam")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.pad")}</th>
                    <th className={thClass}>{tr("common.wie")}</th>
                    <th className={thClass}>{tr("common.rol")}</th>
                    <th className={thClass} />
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((a) => (
                    <tr key={a.path + a.ugid + a.roleid}>
                      <td className={cx(tdClass, "font-mono text-xs")}>
                        {a.path}
                        {a.propagate === false && <span className="ml-1 text-slate-500">{tr("p.pbs.toegang.niet_erven")}</span>}
                      </td>
                      <td className={tdClass}>{a.ugid}</td>
                      <td className={tdClass}>{a.roleid}</td>
                      <td className={cx(tdClass, "text-right")}>
                        <Button
                          variant="secondary-danger"
                          disabled={pending}
                          onClick={async () => {
                            if (await askConfirm(tr("p.pbs.toegang.op_afnemen_van", { roleid: a.roleid, path: a.path, ugid: a.ugid }), { danger: true, confirmLabel: tr("p.pbs.toegang.afnemen") }))
                              void run({ method: "set", path: "/access/acl", params: { path: a.path, role: a.roleid, "auth-id": a.ugid, delete: "1" } });
                          }}
                        >
                          {tr("p.pbs.toegang.afnemen")}</Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </div>
      {open && (
        <CallForm
          id={id}
          title={tr("p.pbs.toegang.recht_geven")}
          fields={[
            { key: "path", label: tr("common.pad"), required: true, placeholder: "/datastore/store1", hint: tr("p.pbs.toegang.alles_datastore_naam_namespace_remote") },
            { key: "auth-id", label: tr("p.pbs.toegang.gebruiker_of_token"), required: true, placeholder: "pve@pbs!pve" },
            { key: "role", label: tr("common.rol"), type: "select", options: roles.map((r) => ({ value: r, label: r })) },
            { key: "propagate", label: tr("p.pbs.toegang.ook_voor_alles_eronder"), type: "checkbox" },
          ]}
          initial={{ path: srv.datastores[0] ? `/datastore/${srv.datastores[0]}` : "/", role: "DatastoreBackup", propagate: "1" }}
          method="set"
          path="/access/acl"
          onlyChanged={false}
          submitLabel={tr("p.pbs.toegang.geven")}
          onClose={() => setOpen(false)}
        />
      )}
    </Card>
  );
}
