"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { toast } from "@/components/Toast";
import { Alert, Button, Card, Field, Input, Select } from "@/components/ui";
import { api, ApiError, unwrap } from "@/lib/api/client";
import { useMe } from "@/lib/auth";
import { tr, fmtLocale } from "@/lib/tr";

const accountsKey = ["auth", "oidc", "accounts"] as const;

// AccountsCard (backlog 293): welke accounts 2FA hebben en aan Authentik
// gekoppeld zijn. De beheerder ontkoppelt een ander account met zijn eigen
// wachtwoord; het lokale wachtwoord en de 2FA van dat account blijven.
export function AccountsCard() {
  const qc = useQueryClient();
  const me = useMe().data;
  const isAdmin = me?.user.role === "admin";
  const q = useQuery({
    queryKey: accountsKey,
    enabled: isAdmin,
    queryFn: async () => unwrap(await api.GET("/auth/oidc/accounts")).items,
  });
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [now] = useState(() => Date.now());
  const unlink = useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await api.POST("/auth/oidc/accounts/{userId}/unlink", {
          params: { path: { userId: id } },
          body: { password },
        }),
      ),
    onSuccess: () => {
      setPassword("");
      void qc.invalidateQueries({ queryKey: accountsKey });
      toast(tr("c.settings.accountscard.ontkoppeld_van_authentik_de_sessies"));
    },
  });
  // Backlog 313: een ander account uitschakelen of weer inschakelen.
  const toggle = useMutation({
    mutationFn: async (v: { id: string; disabled: boolean }) =>
      unwrap(
        await api.PUT("/auth/accounts/{userId}/disabled", {
          params: { path: { userId: v.id } },
          body: {
            disabled: v.disabled,
            password: password || undefined,
            totp_code: code || undefined,
          },
        }),
      ),
    onSuccess: (_d, v) => {
      setPassword("");
      setCode("");
      void qc.invalidateQueries({ queryKey: accountsKey });
      toast(v.disabled ? tr("c.settings.accountscard.account_uitgeschakeld_de_sessies_zijn") : tr("c.settings.accountscard.account_weer_ingeschakeld"));
    },
  });
  // Backlog 347: de sessies van een ander account; één afmelden zonder het
  // account uit te schakelen.
  const [sessFor, setSessFor] = useState<{ id: string; username: string } | null>(null);
  const sessions = useQuery({
    queryKey: ["auth", "accounts", sessFor?.id, "sessions"],
    enabled: sessFor !== null,
    queryFn: async () =>
      unwrap(await api.GET("/auth/accounts/{userId}/sessions", { params: { path: { userId: sessFor?.id ?? "" } } })).items,
  });
  const endSession = useMutation({
    mutationFn: async (v: { userId: string; id: string }) =>
      unwrap(
        await api.POST("/auth/accounts/{userId}/sessions/{id}/end", {
          params: { path: { userId: v.userId, id: v.id } },
          body: { password: password || undefined, totp_code: code || undefined },
        }),
      ),
    onSuccess: () => {
      setPassword("");
      setCode("");
      void sessions.refetch();
      toast(tr("c.settings.accountscard.sessie_afgemeld_het_account_blijft"));
    },
  });
  // Backlog 346: een notitie per account (wie, waarvoor, waar het wachtwoord ligt).
  const setNote = useMutation({
    mutationFn: async (v: { id: string; note: string }) =>
      unwrap(
        await api.PUT("/auth/accounts/{userId}/note", {
          params: { path: { userId: v.id } },
          body: { note: v.note },
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: accountsKey });
      toast(tr("c.settings.accountscard.notitie_bewaard"));
    },
  });
  // Backlog 326: de rol van een ander account wijzigen.
  const setRole = useMutation({
    mutationFn: async (v: { id: string; role: "admin" | "viewer" }) =>
      unwrap(
        await api.PUT("/auth/accounts/{userId}/role", {
          params: { path: { userId: v.id } },
          body: {
            role: v.role,
            password: password || undefined,
            totp_code: code || undefined,
          },
        }),
      ),
    onSuccess: (_d, v) => {
      setPassword("");
      setCode("");
      void qc.invalidateQueries({ queryKey: accountsKey });
      toast(v.role === "admin" ? tr("c.settings.accountscard.rol_gewijzigd_naar_beheerder") : tr("c.settings.accountscard.rol_gewijzigd_naar_kijker_alleen"));
    },
  });
  // Backlog 327: break-glass, de lokale noodweg als Authentik plat ligt.
  const setBreakGlass = useMutation({
    mutationFn: async (v: { id: string; on: boolean }) =>
      unwrap(
        await api.PUT("/auth/accounts/{userId}/break-glass", {
          params: { path: { userId: v.id } },
          body: {
            break_glass: v.on,
            password: password || undefined,
            totp_code: code || undefined,
          },
        }),
      ),
    onSuccess: (_d, v) => {
      setPassword("");
      setCode("");
      void qc.invalidateQueries({ queryKey: accountsKey });
      toast(v.on ? tr("c.settings.accountscard.dit_account_is_nu_het") : tr("c.settings.accountscard.break_glass_weggehaald"));
    },
  });
  // Backlog 329: een ander account herstellen (zoals de CLI-reset).
  const [reset, setReset] = useState<{
    username: string;
    temp_password: string;
    expires_at: string;
  } | null>(null);
  const doReset = useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await api.POST("/auth/accounts/{userId}/reset", {
          params: { path: { userId: id } },
          body: {
            password: password || undefined,
            totp_code: code || undefined,
          },
        }),
      ),
    onSuccess: (d) => {
      setPassword("");
      setCode("");
      setReset(d);
      void qc.invalidateQueries({ queryKey: accountsKey });
    },
  });
  // Backlog 325: een lokale gebruiker aanmaken met een tijdelijk wachtwoord.
  const [newName, setNewName] = useState("");
  const [newRole, setNewRole] = useState<"admin" | "viewer">("viewer");
  const [created, setCreated] = useState<{
    username: string;
    temp_password: string;
    expires_at: string;
  } | null>(null);
  const create = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.POST("/auth/accounts", {
          body: {
            username: newName.trim(),
            role: newRole,
            password: password || undefined,
            totp_code: code || undefined,
          },
        }),
      ),
    onSuccess: (d) => {
      setPassword("");
      setCode("");
      setNewName("");
      setCreated(d);
      void qc.invalidateQueries({ queryKey: accountsKey });
    },
  });
  const errOf = (e: unknown) => (e instanceof ApiError ? e.message : null);
  const err =
    errOf(unlink.error) ??
    errOf(toggle.error) ??
    errOf(create.error) ??
    errOf(setRole.error) ??
    errOf(setBreakGlass.error) ??
    errOf(doReset.error);
  const confirmed = !!password || !!code;
  const rows = q.data ?? [];
  const linked = rows.filter((a) => a.authentik_linked).length;
  // Backlog 345: met Authentik aan, wie nog te koppelen is (break-glass
  // blijft altijd lokaal en telt niet).
  const sso = useQuery({
    queryKey: ["auth", "oidc"],
    queryFn: async () => unwrap(await api.GET("/auth/oidc")),
    staleTime: 60_000,
  });
  const teKoppelen = sso.data?.enabled
    ? rows.filter((a) => !a.disabled && !a.break_glass && !a.authentik_linked).map((a) => a.username)
    : [];
  const zonder2fa = rows.filter((a) => !a.disabled && !a.totp_enabled).length;
  // Backlog 302: accounts die al 90 dagen (of nooit) aanmeldden.
  const oud = rows.filter((a) => !a.disabled && (!a.last_login_at || now - new Date(a.last_login_at).getTime() > 90 * 86_400_000)).length;

  // Backlog 348: een kijker ziet uitleg in plaats van "laden mislukte".
  if (me && !isAdmin) {
    return (
      <Card title={tr("c.settings.accountscard.accounts")}>
        <p className="text-sm text-slate-600 dark:text-slate-300">
          {tr("c.settings.accountscard.alleen_een_beheerder_maakt_accounts")}</p>
      </Card>
    );
  }
  return (
    <Card title={tr("c.settings.accountscard.accounts")}>
      <div className="space-y-3 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.settings.accountscard.elk_account_meldt_altijd_lokaal")}{rows.length > 0 && tr("c.settings.accountscard.van_gekoppeld_actief_zonder_2fa", { linked, length: rows.length, zonder2fa })}
          {oud > 0 && tr("c.settings.accountscard.actief_zonder_login_in_90", { oud })}
        </p>
        {teKoppelen.length > 0 && (
          <Alert kind="info">
            {tr("c.settings.accountscard.overstap_naar_authentik_nog_te", { count: teKoppelen.length, teKoppelen: teKoppelen.join(", ") })}</Alert>
        )}
        {q.isError && <Alert>{tr("c.settings.accountscard.de_accounts_laden_mislukte")}</Alert>}
        {rows.length > 0 && (
          <div className="overflow-x-auto">
            <table className="w-full text-left">
              <thead className="text-xs text-slate-500">
                <tr>
                  <th className="py-1 pr-3 font-medium">{tr("common.gebruiker")}</th>
                  <th className="py-1 pr-3 font-medium">{tr("common.rol")}</th>
                  <th className="py-1 pr-3 font-medium">2FA</th>
                  <th className="py-1 pr-3 font-medium">{tr("common.authentik")}</th>
                  <th className="py-1 pr-3 font-medium">{tr("c.settings.accountscard.laatst_aangemeld")}</th>
                  <th className="py-1" />
                </tr>
              </thead>
              <tbody>
                {rows.map((a) => (
                  <tr key={a.id} className="border-t border-slate-100 dark:border-slate-800">
                    <td className="py-1.5 pr-3">
                      {a.username}
                      {a.break_glass && (
                        <span className="ml-1 rounded bg-red-100 px-1 text-xs text-red-800 dark:bg-red-900/40 dark:text-red-200">
                          {tr("c.settings.accountscard.break_glass")}</span>
                      )}
                      {a.disabled && <span className="ml-1 text-xs text-slate-500">{tr("c.settings.accountscard.uitgeschakeld")}</span>}
                      {a.note && <span className="block max-w-xs whitespace-pre-line text-xs text-slate-500">{a.note}</span>}
                    </td>
                    <td className="py-1.5 pr-3">{a.role === "admin" ? tr("c.settings.accountscard.beheerder") : tr("c.settings.accountscard.kijker")}</td>
                    <td className="py-1.5 pr-3">
                      {a.totp_enabled ? tr("common.ja") : <span className="text-amber-700 dark:text-amber-300">{tr("common.nee")}</span>}
                    </td>
                    <td className="py-1.5 pr-3">{a.authentik_linked ? tr("c.settings.accountscard.gekoppeld") : "—"}</td>
                    <td className="py-1.5 pr-3">
                      {a.temp_password_expires_at && (
                        <span
                          className={
                            new Date(a.temp_password_expires_at).getTime() < now
                              ? "block text-xs text-red-700 dark:text-red-300"
                              : "block text-xs text-amber-700 dark:text-amber-300"
                          }
                        >
                          {new Date(a.temp_password_expires_at).getTime() < now
                            ? tr("c.settings.accountscard.tijdelijk_wachtwoord_verlopen_herstellen")
                            : tr("c.settings.accountscard.wacht_op_eerste_login_tot", { v: new Date(a.temp_password_expires_at).toLocaleString(fmtLocale()) })}
                        </span>
                      )}
                      {a.last_login_at ? (
                        <span title={new Date(a.last_login_at).toLocaleString(fmtLocale())}>
                          {new Date(a.last_login_at).toLocaleDateString(fmtLocale())}
                          {a.last_login_method === "oidc" ? " (Authentik)" : ""}
                        </span>
                      ) : (
                        <span className="text-slate-500">{tr("common.nooit")}</span>
                      )}
                    </td>
                    <td className="space-x-2 whitespace-nowrap py-1.5 text-right">
                      {me?.user.role === "admin" && (
                        <Button
                          type="button"
                          variant="secondary"
                          disabled={setNote.isPending}
                          onClick={() => {
                            const v = window.prompt(
                              tr("c.settings.accountscard.notitie_bij_wie_waarvoor_waar", { username: a.username }),
                              a.note,
                            );
                            if (v !== null && v.trim() !== a.note) setNote.mutate({ id: a.id, note: v });
                          }}
                        >
                          {tr("c.settings.accountscard.notitie")}</Button>
                      )}
                      {me?.user.role === "admin" && a.id !== me.user.id && (
                        <Button
                          type="button"
                          variant="secondary"
                          onClick={() => setSessFor(sessFor?.id === a.id ? null : { id: a.id, username: a.username })}
                        >
                          {sessFor?.id === a.id ? tr("c.settings.accountscard.sessies_verbergen") : tr("common.sessies")}
                        </Button>
                      )}
                      {me && a.id !== me.user.id && !a.disabled && (
                        <Button
                          type="button"
                          variant="secondary"
                          disabled={!confirmed || doReset.isPending}
                          title={confirmed ? undefined : tr("c.settings.accountscard.vul_eerst_je_eigen_wachtwoord")}
                          onClick={async () => {
                            if (
                              await askConfirm(tr("common.f.herstellen_vraag", { name: a.username }), {
                                confirmLabel: tr("c.settings.accountscard.herstellen"),
                                what: tr("c.settings.accountscard.de_2fa_en_het_wachtwoord", { username: a.username }),
                                undo: tr("c.settings.accountscard.niet_ongedaan_te_maken_het"),
                              })
                            )
                              doReset.mutate(a.id);
                          }}
                        >
                          {tr("c.settings.accountscard.herstellen_2")}</Button>
                      )}
                      {me && a.id !== me.user.id && (a.break_glass || (a.role === "admin" && !a.authentik_linked)) && (
                        <Button
                          type="button"
                          variant="secondary"
                          disabled={!confirmed || setBreakGlass.isPending}
                          title={confirmed ? undefined : tr("c.settings.accountscard.vul_eerst_je_eigen_wachtwoord")}
                          onClick={async () => {
                            const ok = a.break_glass
                              ? await askConfirm(tr("c.settings.accountscard.geen_break_glass_meer", { username: a.username }), {
                                  confirmLabel: tr("common.weghalen"),
                                  what: tr("c.settings.accountscard.blijft_beheerder_en_kan_daarna", { username: a.username }),
                                  undo: tr("c.settings.accountscard.opnieuw_instellen_kan_hier"),
                                })
                              : await askConfirm(tr("c.settings.accountscard.het_break_glass_account_maken", { username: a.username }), {
                                  confirmLabel: tr("c.settings.accountscard.break_glass_maken"),
                                  what: tr("c.settings.accountscard.blijft_altijd_beheerder_kan_nooit", { username: a.username }),
                                  undo: tr("c.settings.accountscard.weghalen_kan_hier"),
                                });
                            if (ok)
                              setBreakGlass.mutate({
                                id: a.id,
                                on: !a.break_glass,
                              });
                          }}
                        >
                          {a.break_glass ? tr("c.settings.accountscard.geen_break_glass") : tr("c.settings.accountscard.break_glass_2")}
                        </Button>
                      )}
                      {me && a.id !== me.user.id && !a.disabled && !a.break_glass && (
                        <Button
                          type="button"
                          variant="secondary"
                          disabled={!confirmed || setRole.isPending}
                          title={confirmed ? undefined : tr("c.settings.accountscard.vul_eerst_je_eigen_wachtwoord")}
                          onClick={async () => {
                            const naar = a.role === "admin" ? "viewer" : "admin";
                            if (
                              await askConfirm(naar === "admin" ? tr("c.settings.accounts.beheerder_maken_vraag", { name: a.username }) : `${a.username} ${tr("c.settings.accountscard.alleen_lezen_maken")}?`, {
                                confirmLabel: tr("c.settings.accountscard.rol_wijzigen"),
                                what:
                                  naar === "admin"
                                    ? tr("c.settings.accountscard.kan_daarna_alles_wijzigen_ook", { username: a.username })
                                    : tr("c.settings.accountscard.kan_daarna_alleen_nog_kijken", { username: a.username }),
                                undo: a.authentik_linked
                                  ? tr("c.settings.accountscard.terugzetten_kan_hier_met_authentik")
                                  : tr("c.settings.accountscard.terugzetten_kan_hier"),
                              })
                            )
                              setRole.mutate({ id: a.id, role: naar });
                          }}
                        >
                          {a.role === "admin" ? tr("c.settings.accountscard.alleen_lezen") : tr("c.settings.accountscard.beheerder_2")}
                        </Button>
                      )}
                      {me && a.id !== me.user.id && (
                        <Button
                          type="button"
                          variant="secondary"
                          disabled={!confirmed || toggle.isPending}
                          title={confirmed ? undefined : tr("c.settings.accountscard.vul_eerst_je_eigen_wachtwoord")}
                          onClick={async () => {
                            const ok = a.disabled
                              ? await askConfirm(tr("common.weer_inschakelen_vraag", { name: a.username }), {
                                  confirmLabel: tr("c.settings.accountscard.inschakelen"),
                                  what: tr("c.settings.accountscard.kan_daarna_weer_aanmelden_met", { username: a.username }),
                                  undo: tr("c.settings.accountscard.opnieuw_uitschakelen_kan_hier"),
                                })
                              : await askConfirm(tr("common.f.uitschakelen_vraag", { name: a.username }), {
                                  confirmLabel: tr("c.settings.accountscard.uitschakelen"),
                                  what: tr("c.settings.accountscard.kan_niet_meer_aanmelden_lokaal", { username: a.username }),
                                  undo: tr("c.settings.accountscard.weer_inschakelen_kan_hier_wachtwoord"),
                                });
                            if (ok)
                              toggle.mutate({
                                id: a.id,
                                disabled: !a.disabled,
                              });
                          }}
                        >
                          {a.disabled ? tr("c.settings.accountscard.inschakelen_2") : tr("c.settings.accountscard.uitschakelen_2")}
                        </Button>
                      )}
                      {a.authentik_linked && (
                        <Button
                          type="button"
                          variant="secondary"
                          disabled={!password || unlink.isPending}
                          title={password ? undefined : tr("c.settings.accountscard.vul_eerst_je_eigen_wachtwoord_2")}
                          onClick={async () => {
                            if (
                              await askConfirm(tr("c.settings.accountscard.ontkoppelen_van_authentik", { username: a.username }), {
                                confirmLabel: tr("common.ontkoppelen"),
                                what: tr("c.settings.accountscard.aanmelden_via_authentik_op_kan", { username: a.username }),
                                undo: tr("c.settings.accountscard.koppelt_opnieuw_bij_instellingen_authent", { username: a.username }),
                              })
                            )
                              unlink.mutate(a.id);
                          }}
                        >
                          {tr("c.settings.accountscard.ontkoppelen")}</Button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {sessFor && (
          <div className="space-y-2 rounded border border-slate-200 p-3 dark:border-slate-700">
            <p className="font-medium">{tr("c.settings.accountscard.sessies_van", { username: sessFor.username })}</p>
            {sessions.isError && <Alert>{tr("c.settings.accountscard.de_sessies_laden_mislukte")}</Alert>}
            {sessions.data?.length === 0 && <p className="text-slate-500">{tr("c.settings.accountscard.geen_actieve_sessies")}</p>}
            {(sessions.data ?? []).map((x) => (
              <div
                key={x.id}
                className="flex flex-wrap items-center justify-between gap-2 border-t border-slate-100 pt-2 dark:border-slate-800"
              >
                <span>
                  {x.ip} · {x.user_agent.slice(0, 60) || tr("c.settings.accountscard.onbekende_browser")}
                  <span className="block text-xs text-slate-500">
                    {tr("c.settings.accountscard.aangemeld")}{" "}{new Date(x.created_at).toLocaleString(fmtLocale())}{tr("c.settings.accountscard.laatst_actief")}{" "}
                    {new Date(x.last_seen_at).toLocaleString(fmtLocale())}
                  </span>
                </span>
                <Button
                  type="button"
                  variant="secondary"
                  disabled={!confirmed || endSession.isPending}
                  title={confirmed ? undefined : tr("c.settings.accountscard.vul_eerst_je_eigen_wachtwoord")}
                  onClick={async () => {
                    if (
                      await askConfirm(tr("c.settings.accountscard.deze_sessie_van_afmelden", { username: sessFor.username }), {
                        confirmLabel: tr("c.settings.accountscard.afmelden"),
                        what: tr("c.settings.accountscard.de_browser_op_moet_opnieuw", { ip: x.ip }),
                        undo: tr("c.settings.accountscard.kan_gewoon_opnieuw_aanmelden", { username: sessFor.username }),
                      })
                    )
                      endSession.mutate({ userId: sessFor.id, id: x.id });
                  }}
                >
                  {tr("c.settings.accountscard.afmelden_2")}</Button>
              </div>
            ))}
          </div>
        )}
        <div className="space-y-2 rounded border border-slate-200 p-3 dark:border-slate-700">
          <p className="font-medium">{tr("c.settings.accountscard.lokale_gebruiker_toevoegen")}</p>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("c.settings.accountscard.gebruikersnaam")} htmlFor="accounts-new-name">
              <Input id="accounts-new-name" autoComplete="off" value={newName} onChange={(e) => setNewName(e.target.value)} />
            </Field>
            <Field label={tr("common.rol")} htmlFor="accounts-new-role">
              <Select id="accounts-new-role" value={newRole} onChange={(e) => setNewRole(e.target.value as "admin" | "viewer")}>
                <option value="viewer">{tr("c.settings.accountscard.alleen_lezen_kijker")}</option>
                <option value="admin">{tr("c.settings.accountscard.beheerder")}</option>
              </Select>
            </Field>
          </div>
          <Button
            type="button"
            variant="secondary"
            disabled={!newName.trim() || !confirmed || create.isPending}
            title={confirmed ? undefined : tr("c.settings.accountscard.vul_eerst_je_eigen_wachtwoord")}
            onClick={async () => {
              if (
                await askConfirm(tr("c.settings.accountscard.aanmaken_als", { newName: newName.trim(), v: newRole === "admin" ? tr("common.woord.beheerder") : tr("common.woord.kijker") }), {
                  confirmLabel: tr("common.aanmaken"),
                  what: tr("c.settings.accountscard.je_krijgt_een_keer_een"),
                  undo: tr("c.settings.accountscard.uitschakelen_kan_hier_niets_wordt"),
                })
              )
                create.mutate();
            }}
          >
            {tr("c.settings.accountscard.aanmaken")}</Button>
          {reset && (
            <Alert kind="success">
              {tr("c.settings.accountscard.is_hersteld_tijdelijk_wachtwoord_staat", { username: reset.username })}{" "}
              <code className="select-all font-mono">{reset.temp_password}</code>{tr("c.settings.accountscard.het_werkt_een_keer_tot")}{" "}
              {new Date(reset.expires_at).toLocaleString(fmtLocale())}.{" "}
              <button type="button" className="underline" onClick={() => setReset(null)}>
                {tr("common.verbergen")}</button>
            </Alert>
          )}
          {created && (
            <Alert kind="success">
              {tr("c.settings.accountscard.is_aangemaakt_tijdelijk_wachtwoord_staat", { username: created.username })}{" "}
              <code className="select-all font-mono">{created.temp_password}</code>{tr("c.settings.accountscard.het_werkt_een_keer_tot")}{" "}
              {new Date(created.expires_at).toLocaleString(fmtLocale())}.{" "}
              <button type="button" className="underline" onClick={() => setCreated(null)}>
                {tr("common.verbergen")}</button>
            </Alert>
          )}
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field
            label={tr("c.settings.accountscard.je_eigen_wachtwoord")}
            htmlFor="accounts-unlink-pw"
            hint={tr("c.settings.accountscard.nodig_om_een_account_aan")}
          >
            <Input
              id="accounts-unlink-pw"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
          <Field label={tr("c.settings.accountscard.of_je_2fa_code")} htmlFor="accounts-code" hint={tr("c.settings.accountscard.met_2fa_aan_volstaat_de")}>
            <Input
              id="accounts-code"
              inputMode="numeric"
              autoComplete="one-time-code"
              value={code}
              onChange={(e) => setCode(e.target.value)}
            />
          </Field>
        </div>
        {err && <Alert>{err}</Alert>}
      </div>
    </Card>
  );
}
