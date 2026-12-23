"use client";

import { useQueryClient } from "@tanstack/react-query";
import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { ActionMenu, DatacenterGate, TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { createPveToken, usePveGet, type Datacenter, type PveAcl, type PveGroup, type PveRealm, type PveRole, type PveTokenCreated, type PveUser } from "@/lib/pve";
import { tr, fmtLocale } from "@/lib/tr";

// Gebruikers, groepen, rechten en API-tokens van Proxmox (fase 26 M6).
// Alleen voor beheerders: /access is voor kijkers afgeschermd.

export default function AccessPage() {
  const isAdmin = useIsAdmin();
  return (
    <div className="space-y-6">
      <PageHeader title={tr("p.proxmox.toegang.gebruikers_en_tokens")} description={tr("p.proxmox.toegang.wie_in_proxmox_mag_inloggen")} />
      {isAdmin ? (
        <Suspense>
          <DatacenterGate>{(dc) => <AccessView key={dc.id} dc={dc} />}</DatacenterGate>
        </Suspense>
      ) : (
        <Alert kind="info">{tr("p.proxmox.toegang.alleen_een_beheerder_van_clusterforge")}</Alert>
      )}
    </div>
  );
}

const groupsOf = (u: PveUser) => (Array.isArray(u.groups) ? u.groups : (u.groups ?? "").split(",").filter(Boolean));

function AccessView({ dc }: { dc: Datacenter }) {
  const users = usePveGet<PveUser[]>(dc.id, "/access/users", { params: { full: "1" }, refetch: 60_000 });
  const groups = usePveGet<PveGroup[]>(dc.id, "/access/groups", { refetch: 120_000 });
  const acl = usePveGet<PveAcl[]>(dc.id, "/access/acl", { refetch: 60_000 });
  const roles = usePveGet<PveRole[]>(dc.id, "/access/roles", { refetch: false });
  const realms = usePveGet<PveRealm[]>(dc.id, "/access/domains", { refetch: false });
  const { run, pending, banner } = useCallRunner(dc.id);
  const qc = useQueryClient();
  const [dialog, setDialog] = useState<
    | { kind: "user"; u?: PveUser }
    | { kind: "password"; u: PveUser }
    | { kind: "delete"; u: PveUser }
    | { kind: "token"; u: PveUser }
    | { kind: "shown"; t: PveTokenCreated }
    | { kind: "group" }
    | { kind: "acl" }
    | null
  >(null);
  const close = () => setDialog(null);
  const [now] = useState(() => Date.now());
  const list = [...(users.data ?? [])].sort((a, b) => a.userid.localeCompare(b.userid));

  return (
    <div className="space-y-4">
      {banner}
      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("common.gebruikers")}</span>
            <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "user" })}>
              {tr("p.proxmox.toegang.gebruiker_toevoegen")}</Button>
          </span>
        }
      >
        <QueryState q={users}>
          {list.length === 0 ? (
            <Empty>{tr("p.proxmox.toegang.geen_gebruikers")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.gebruiker")}</th>
                    <th className={thClass}>{tr("p.proxmox.toegang.groepen")}</th>
                    <th className={thClass}>{tr("p.proxmox.toegang.api_tokens")}</th>
                    <th className={thClass}>{tr("common.status")}</th>
                    <th className={`${thClass} relative`}>
                      <span className="sr-only">{tr("common.acties")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {list.map((u) => {
                    const expired = !!u.expire && u.expire * 1000 < now;
                    return (
                      <tr key={u.userid} className="align-top">
                        <td className={tdClass}>
                          <span className="font-medium">{u.userid}</span>
                          <span className="block text-xs text-slate-500">
                            {[[u.firstname, u.lastname].filter(Boolean).join(" "), u.email].filter(Boolean).join(" · ")}
                          </span>
                          {u.comment && <span className="block text-xs text-slate-500">{u.comment}</span>}
                        </td>
                        <td className={tdClass}>{groupsOf(u).join(", ") || "–"}</td>
                        <td className={tdClass}>
                          {(u.tokens ?? []).length === 0 ? (
                            <span className="text-slate-500">–</span>
                          ) : (
                            <ul className="space-y-1">
                              {u.tokens!.map((t) => (
                                <li key={t.tokenid} className="flex items-center gap-2 text-xs">
                                  <span className="font-mono">{t.tokenid}</span>
                                  {t.privsep ? <Badge tone="blue">{tr("p.proxmox.toegang.eigen_rechten")}</Badge> : <Badge tone="amber">{tr("p.proxmox.toegang.rechten_van_gebruiker")}</Badge>}
                                  {t.expire ? <span className="text-slate-500">{tr("common.tot_2")}{" "}{new Date(t.expire * 1000).toLocaleDateString(fmtLocale())}</span> : null}
                                  <button
                                    type="button"
                                    className="text-slate-500 hover:text-red-600"
                                    aria-label={tr("p.proxmox.toegang.token_intrekken", { tokenid: t.tokenid })}
                                    disabled={pending}
                                    onClick={async () => {
                                      if (await askConfirm(tr("p.proxmox.toegang.token_intrekken_programma_s_die", { userid: u.userid, tokenid: t.tokenid })))
                                        void run({ method: "delete", path: `/access/users/${u.userid}/token/${t.tokenid}` });
                                    }}
                                  >
                                    {tr("p.proxmox.toegang.intrekken")}</button>
                                </li>
                              ))}
                            </ul>
                          )}
                        </td>
                        <td className={tdClass}>
                          {u.enable === 0 ? <Badge tone="slate">{tr("common.uit")}</Badge> : expired ? <Badge tone="red">{tr("common.verlopen")}</Badge> : <Badge tone="green">{tr("common.actief_2")}</Badge>}
                        </td>
                        <td className={tdClass + " text-right"}>
                          <ActionMenu
                            disabled={pending}
                            items={[
                              { label: tr("p.proxmox.toegang.api_token_maken"), onClick: () => setDialog({ kind: "token", u }) },
                              { label: tr("common.wijzigen"), onClick: () => setDialog({ kind: "user", u }) },
                              ...(u.userid.endsWith("@pve") || u.userid.endsWith("@pam") ? [{ label: tr("p.proxmox.toegang.wachtwoord_wijzigen"), onClick: () => setDialog({ kind: "password", u }) }] : []),
                              { label: u.enable === 0 ? tr("common.aanzetten") : tr("common.uitzetten"), onClick: () => void run({ method: "set", path: `/access/users/${u.userid}`, params: { enable: u.enable === 0 ? "1" : "0" } }) },
                              ...(u.userid !== "root@pam" ? [{ label: tr("common.verwijderen_3"), onClick: () => setDialog({ kind: "delete", u }), danger: true }] : []),
                            ]}
                          />
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>

      <div className="grid gap-4 lg:grid-cols-[1fr_2fr]">
        <Card
          title={
            <span className="flex items-center justify-between gap-2">
              <span>{tr("p.proxmox.toegang.groepen")}</span>
              <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "group" })}>
                {tr("common.toevoegen")}</Button>
            </span>
          }
        >
          <QueryState q={groups}>
            {(groups.data ?? []).length === 0 ? (
              <Empty>{tr("p.proxmox.toegang.geen_groepen")}</Empty>
            ) : (
              <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
                {groups.data!.map((g) => (
                  <li key={g.groupid} className="flex items-center justify-between gap-2 py-1.5">
                    <span>
                      <span className="font-medium">{g.groupid}</span>
                      {g.comment && <span className="block text-xs text-slate-500">{g.comment}</span>}
                    </span>
                    <Button
                      variant="secondary"
                      disabled={pending}
                      onClick={async () => {
                        if (await askConfirm(tr("p.proxmox.toegang.groep_weghalen_de_rechten_van", { groupid: g.groupid }))) void run({ method: "delete", path: `/access/groups/${g.groupid}` });
                      }}
                    >
                      {tr("common.weghalen")}</Button>
                  </li>
                ))}
              </ul>
            )}
          </QueryState>
        </Card>

        <Card
          title={
            <span className="flex items-center justify-between gap-2">
              <span>{tr("common.rechten")}</span>
              <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "acl" })}>
                {tr("p.proxmox.toegang.recht_geven")}</Button>
            </span>
          }
        >
          <QueryState q={acl}>
            {(acl.data ?? []).length === 0 ? (
              <Empty>{tr("p.proxmox.toegang.nog_geen_rechten_alleen_root")}</Empty>
            ) : (
              <div className="relative -mx-4 overflow-x-auto sm:mx-0">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("common.op_2")}</th>
                      <th className={thClass}>{tr("common.wie")}</th>
                      <th className={thClass}>{tr("common.rol")}</th>
                      <th className={`${thClass} relative`}>
                        <span className="sr-only">{tr("common.acties")}</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {acl.data!.map((a) => (
                      <tr key={`${a.path}-${a.type}-${a.ugid}-${a.roleid}`}>
                        <td className={tdClass + " font-mono text-xs"}>
                          {a.path}
                          {a.propagate ? <span className="block font-sans text-slate-500">{tr("p.proxmox.toegang.en_alles_eronder")}</span> : null}
                        </td>
                        <td className={tdClass}>
                          {a.ugid} <span className="text-xs text-slate-500">{a.type === "group" ? tr("p.proxmox.toegang.groep") : a.type === "token" ? "token" : tr("p.proxmox.toegang.gebruiker")}</span>
                        </td>
                        <td className={tdClass}>{a.roleid}</td>
                        <td className={tdClass + " text-right"}>
                          <Button
                            variant="secondary"
                            disabled={pending}
                            onClick={async () => {
                              if (!(await askConfirm(tr("p.proxmox.toegang.van_op_intrekken", { roleid: a.roleid, ugid: a.ugid, path: a.path })))) return;
                              const who = a.type === "group" ? "groups" : a.type === "token" ? "tokens" : "users";
                              void run({ method: "set", path: "/access/acl", params: { path: a.path, roles: a.roleid, [who]: a.ugid, delete: "1" } });
                            }}
                          >
                            {tr("common.intrekken")}</Button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </QueryState>
        </Card>
      </div>

      {dialog?.kind === "user" && (
        <UserDialog edit={dialog.u} realms={realms.data ?? []} groups={(groups.data ?? []).map((g) => g.groupid)} taken={list.map((u) => u.userid)} run={run} pending={pending} onClose={close} />
      )}
      {dialog?.kind === "password" && <PasswordDialog u={dialog.u} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "delete" && (
        <TypedConfirm
          title={tr("p.proxmox.toegang.verwijderen", { userid: dialog.u.userid })}
          expect={dialog.u.userid}
          confirmLabel={tr("common.verwijderen")}
          pending={pending}
          onClose={close}
          onConfirm={(typed) => void run({ method: "delete", path: `/access/users/${dialog.u.userid}`, confirm: typed }).then((ok) => ok && close())}
        >
          <p className="text-sm">{tr("p.proxmox.toegang.de_gebruiker_zijn_api_tokens")}</p>
        </TypedConfirm>
      )}
      {dialog?.kind === "token" && (
        <TokenDialog
          dc={dc}
          u={dialog.u}
          onClose={close}
          onCreated={(t) => {
            void qc.invalidateQueries({ queryKey: ["pve", dc.id] });
            setDialog({ kind: "shown", t });
          }}
        />
      )}
      {dialog?.kind === "shown" && (
        <Modal title={tr("p.proxmox.toegang.api_token_gemaakt")} onClose={close}>
          <div className="space-y-3 text-sm">
            <Alert kind="info">{tr("p.proxmox.toegang.kopieer_de_waarde_nu_proxmox")}</Alert>
            <Field label={tr("p.proxmox.toegang.token_id")} htmlFor="tk-id">
              <CopyBlock text={dialog.t.full_tokenid} />
            </Field>
            <Field label={tr("common.waarde")} htmlFor="tk-v">
              <CopyBlock text={dialog.t.value} />
            </Field>
            <Field label={tr("p.proxmox.toegang.header_voor_een_programma")} htmlFor="tk-h">
              <CopyBlock text={tr("p.proxmox.toegang.authorization_pveapitoken", { full_tokenid: dialog.t.full_tokenid, value: dialog.t.value })} />
            </Field>
            <p className="text-xs text-slate-500">{tr("p.proxmox.toegang.met_eigen_rechten_heeft_het")}</p>
          </div>
        </Modal>
      )}
      {dialog?.kind === "group" && <GroupDialog taken={(groups.data ?? []).map((g) => g.groupid)} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "acl" && <AclDialog users={list} groups={(groups.data ?? []).map((g) => g.groupid)} roles={roles.data ?? []} run={run} pending={pending} onClose={close} />}
    </div>
  );
}

type Runner = ReturnType<typeof useCallRunner>["run"];

function UserDialog({ edit, realms, groups, taken, run, pending, onClose }: { edit?: PveUser; realms: PveRealm[]; groups: string[]; taken: string[]; run: Runner; pending: boolean; onClose: () => void }) {
  const [name, setName] = useState("");
  const [realm, setRealm] = useState(realms.find((r) => r.type === "pve")?.realm ?? "pve");
  const [password, setPassword] = useState("");
  const [first, setFirst] = useState(edit?.firstname ?? "");
  const [last, setLast] = useState(edit?.lastname ?? "");
  const [email, setEmail] = useState(edit?.email ?? "");
  const [comment, setComment] = useState(edit?.comment ?? "");
  const [inGroups, setInGroups] = useState<string[]>(edit ? groupsOf(edit) : []);
  const [expire, setExpire] = useState(edit?.expire ? new Date(edit.expire * 1000).toISOString().slice(0, 10) : "");
  const userid = edit?.userid ?? `${name}@${realm}`;
  const realmType = realms.find((r) => r.realm === realm)?.type;
  const error = !edit && !/^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(name)
    ? tr("p.proxmox.toegang.geef_een_gebruikersnaam_letters_cijfers")
    : !edit && taken.includes(userid)
      ? tr("p.proxmox.toegang.die_gebruiker_bestaat_al")
      : !edit && realmType === "pve" && password.length < 8
        ? tr("p.proxmox.toegang.een_wachtwoord_heeft_minstens_8")
        : email && !/^\S+@\S+\.\S+$/.test(email)
          ? tr("p.proxmox.toegang.ongeldig_e_mailadres")
          : null;
  const submit = () => {
    const p: Record<string, string> = {};
    const del: string[] = [];
    const opt = (k: string, v: string) => {
      if (v) p[k] = v;
      else if (edit && (edit as Record<string, unknown>)[k]) del.push(k);
    };
    opt("firstname", first);
    opt("lastname", last);
    opt("email", email);
    opt("comment", comment);
    p.groups = inGroups.join(",");
    p.expire = expire ? String(Math.floor(new Date(expire + "T23:59:59").getTime() / 1000)) : "0";
    if (del.length) p.delete = del.join(",");
    const call = edit
      ? { method: "set" as const, path: `/access/users/${edit.userid}`, params: p }
      : { method: "create" as const, path: "/access/users", params: { ...p, userid, ...(realmType === "pve" && password ? { password } : {}) } };
    void run(call).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={edit ? tr("common.f.wijzigen", { name: edit.userid }) : tr("p.proxmox.toegang.gebruiker_toevoegen")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending} error={error} wide>
      {!edit && (
        <div className="grid gap-3 sm:grid-cols-3">
          <Field label={tr("common.naam")} htmlFor="u-n">
            <Input id="u-n" value={name} onChange={(e) => setName(e.target.value.trim())} />
          </Field>
          <Field label={tr("p.proxmox.toegang.realm")} htmlFor="u-r" hint={realmType === "pam" ? tr("p.proxmox.toegang.de_linux_gebruiker_moet_op") : undefined}>
            <Select id="u-r" value={realm} onChange={(e) => setRealm(e.target.value)}>
              {(realms.length ? realms : [{ realm: "pve", type: "pve" }]).map((r) => (
                <option key={r.realm} value={r.realm}>
                  {r.realm} ({r.type === "pve" ? tr("common.proxmox") : r.type === "pam" ? tr("common.linux") : r.type})
                </option>
              ))}
            </Select>
          </Field>
          {realmType === "pve" && (
            <Field label={tr("common.wachtwoord")} htmlFor="u-p">
              <Input id="u-p" type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
          )}
        </div>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("p.proxmox.toegang.voornaam")} htmlFor="u-f">
          <Input id="u-f" value={first} onChange={(e) => setFirst(e.target.value)} />
        </Field>
        <Field label={tr("p.proxmox.toegang.achternaam")} htmlFor="u-l">
          <Input id="u-l" value={last} onChange={(e) => setLast(e.target.value)} />
        </Field>
        <Field label={tr("common.e_mail")} htmlFor="u-e">
          <Input id="u-e" type="email" value={email} onChange={(e) => setEmail(e.target.value.trim())} />
        </Field>
        <Field label={tr("p.proxmox.toegang.verloopt_op")} htmlFor="u-x" hint={tr("p.proxmox.toegang.leeg_is_nooit")}>
          <Input id="u-x" type="date" value={expire} onChange={(e) => setExpire(e.target.value)} />
        </Field>
      </div>
      <Field label={tr("common.opmerking")} htmlFor="u-c">
        <Input id="u-c" value={comment} onChange={(e) => setComment(e.target.value)} />
      </Field>
      {groups.length > 0 && (
        <fieldset>
          <legend className="text-sm font-medium">{tr("p.proxmox.toegang.groepen")}</legend>
          <div className="mt-1 grid gap-1 sm:grid-cols-3">
            {groups.map((g) => (
              <Check key={g} id={`u-g-${g}`} checked={inGroups.includes(g)} onChange={(v) => setInGroups(v ? [...inGroups, g] : inGroups.filter((x) => x !== g))}>
                {g}
              </Check>
            ))}
          </div>
        </fieldset>
      )}
    </FormModal>
  );
}

function PasswordDialog({ u, run, pending, onClose }: { u: PveUser; run: Runner; pending: boolean; onClose: () => void }) {
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const error = pw.length < 8 ? tr("p.proxmox.toegang.minstens_8_tekens") : pw !== pw2 ? tr("p.proxmox.toegang.de_twee_wachtwoorden_verschillen") : null;
  return (
    <FormModal
      title={tr("p.proxmox.toegang.wachtwoord_van", { userid: u.userid })}
      onClose={onClose}
      onSubmit={() => void run({ method: "set", path: "/access/password", params: { userid: u.userid, password: pw } }).then((ok) => ok && onClose())}
      submitLabel={tr("common.wijzigen")}
      disabled={pending}
      error={error}
    >
      <Field label={tr("common.nieuw_wachtwoord")} htmlFor="pw-1">
        <Input id="pw-1" type="password" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} />
      </Field>
      <Field label={tr("p.proxmox.toegang.nog_eens")} htmlFor="pw-2">
        <Input id="pw-2" type="password" autoComplete="new-password" value={pw2} onChange={(e) => setPw2(e.target.value)} />
      </Field>
      {u.userid.endsWith("@pam") && <p className="text-xs text-slate-500">{tr("p.proxmox.toegang.bij_een_linux_gebruiker_pam")}</p>}
    </FormModal>
  );
}

function TokenDialog({ dc, u, onClose, onCreated }: { dc: Datacenter; u: PveUser; onClose: () => void; onCreated: (t: PveTokenCreated) => void }) {
  const [id, setId] = useState("");
  const [comment, setComment] = useState("");
  const [privsep, setPrivsep] = useState(true);
  const [expire, setExpire] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const error = !/^[A-Za-z][A-Za-z0-9._-]{1,63}$/.test(id)
    ? tr("p.proxmox.toegang.de_naam_begint_met_een")
    : (u.tokens ?? []).some((t) => t.tokenid === id)
      ? tr("p.proxmox.toegang.die_gebruiker_heeft_al_een")
      : err;
  const submit = async () => {
    setBusy(true);
    setErr(null);
    try {
      const t = await createPveToken(dc.id, {
        userid: u.userid,
        tokenid: id,
        privsep,
        ...(comment ? { comment } : {}),
        ...(expire ? { expire: Math.floor(new Date(expire + "T23:59:59").getTime() / 1000) } : {}),
      });
      onCreated(t);
    } catch (e) {
      setErr(e instanceof Error ? e.message : tr("common.mislukt_2"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <FormModal title={tr("p.proxmox.toegang.api_token_voor", { userid: u.userid })} onClose={onClose} onSubmit={() => void submit()} submitLabel={tr("common.maken")} disabled={busy} error={error}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.naam")} htmlFor="tk-n">
          <Input id="tk-n" value={id} onChange={(e) => (setId(e.target.value.trim()), setErr(null))} placeholder={tr("p.proxmox.toegang.homepage")} />
        </Field>
        <Field label={tr("p.proxmox.toegang.verloopt_op")} htmlFor="tk-x" hint={tr("p.proxmox.toegang.leeg_is_nooit")}>
          <Input id="tk-x" type="date" value={expire} onChange={(e) => setExpire(e.target.value)} />
        </Field>
      </div>
      <Field label={tr("common.opmerking")} htmlFor="tk-c">
        <Input id="tk-c" value={comment} onChange={(e) => setComment(e.target.value)} />
      </Field>
      <Check id="tk-p" checked={privsep} onChange={setPrivsep}>
        {tr("p.proxmox.toegang.eigen_rechten_aanbevolen_het_token", { userid: u.userid })}</Check>
    </FormModal>
  );
}

function GroupDialog({ taken, run, pending, onClose }: { taken: string[]; run: Runner; pending: boolean; onClose: () => void }) {
  const [id, setId] = useState("");
  const [comment, setComment] = useState("");
  const error = !/^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(id) ? tr("p.proxmox.toegang.geef_de_groep_een_naam") : taken.includes(id) ? tr("p.proxmox.toegang.die_groep_bestaat_al") : null;
  return (
    <FormModal
      title={tr("p.proxmox.toegang.groep_toevoegen")}
      onClose={onClose}
      onSubmit={() => void run({ method: "create", path: "/access/groups", params: { groupid: id, ...(comment ? { comment } : {}) } }).then((ok) => ok && onClose())}
      submitLabel={tr("common.opslaan")}
      disabled={pending}
      error={error}
    >
      <Field label={tr("common.naam")} htmlFor="g-n">
        <Input id="g-n" value={id} onChange={(e) => setId(e.target.value.trim())} />
      </Field>
      <Field label={tr("common.opmerking")} htmlFor="g-c">
        <Input id="g-c" value={comment} onChange={(e) => setComment(e.target.value)} />
      </Field>
    </FormModal>
  );
}

const commonRoles = [tr("p.proxmox.toegang.pveauditor"), tr("p.proxmox.toegang.pvevmuser"), tr("p.proxmox.toegang.pvevmadmin"), "PVEDatastoreUser", tr("p.proxmox.toegang.pveadmin"), tr("p.proxmox.toegang.administrator")];

function AclDialog({ users, groups, roles, run, pending, onClose }: { users: PveUser[]; groups: string[]; roles: PveRole[]; run: Runner; pending: boolean; onClose: () => void }) {
  const tokens = users.flatMap((u) => (u.tokens ?? []).map((t) => `${u.userid}!${t.tokenid}`));
  const [kind, setKind] = useState<"users" | "groups" | "tokens">(tokens.length ? "tokens" : "users");
  const options = kind === "users" ? users.map((u) => u.userid) : kind === "groups" ? groups : tokens;
  const [who, setWho] = useState("");
  const target = options.includes(who) ? who : (options[0] ?? "");
  const [path, setPath] = useState("/");
  const roleIds = roles.length ? roles.map((r) => r.roleid).sort((a, b) => Number(commonRoles.includes(b)) - Number(commonRoles.includes(a)) || a.localeCompare(b)) : commonRoles;
  const [role, setRole] = useState(tr("p.proxmox.toegang.pveauditor"));
  const [propagate, setPropagate] = useState(true);
  const error = !target ? tr("p.proxmox.toegang.er_is_niemand_van_deze") : !/^\/[A-Za-z0-9/_.-]*$/.test(path) ? tr("p.proxmox.toegang.een_pad_begint_met_bijvoorbeeld") : null;
  return (
    <FormModal
      title={tr("p.proxmox.toegang.recht_geven")}
      onClose={onClose}
      onSubmit={() => void run({ method: "set", path: "/access/acl", params: { path, roles: role, [kind]: target, propagate: propagate ? "1" : "0" } }).then((ok) => ok && onClose())}
      submitLabel={tr("p.proxmox.toegang.geven")}
      disabled={pending}
      error={error}
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.aan")} htmlFor="acl-k">
          <Select id="acl-k" value={kind} onChange={(e) => setKind(e.target.value as typeof kind)}>
            <option value="users">{tr("common.gebruiker")}</option>
            <option value="groups">{tr("common.groep")}</option>
            <option value="tokens">{tr("common.api_token")}</option>
          </Select>
        </Field>
        <Field label={tr("common.wie")} htmlFor="acl-w">
          <Select id="acl-w" value={target} onChange={(e) => setWho(e.target.value)}>
            {options.map((o) => (
              <option key={o}>{o}</option>
            ))}
          </Select>
        </Field>
        <Field label={tr("common.op_2")} htmlFor="acl-p" hint={tr("p.proxmox.toegang.is_alles_vms_101_is")}>
          <Input id="acl-p" value={path} onChange={(e) => setPath(e.target.value.trim())} className="font-mono" />
        </Field>
        <Field label={tr("common.rol")} htmlFor="acl-r" hint={tr("p.proxmox.toegang.pveauditor_kan_alleen_lezen")}>
          <Select id="acl-r" value={role} onChange={(e) => setRole(e.target.value)}>
            {roleIds.map((r) => (
              <option key={r}>{r}</option>
            ))}
          </Select>
        </Field>
      </div>
      <Check id="acl-pr" checked={propagate} onChange={setPropagate}>
        {tr("p.proxmox.toegang.ook_alles_eronder")}</Check>
    </FormModal>
  );
}
