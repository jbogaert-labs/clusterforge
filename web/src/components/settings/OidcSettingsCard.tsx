"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { toast } from "@/components/Toast";
import { Alert, Button, Card, Field, Input } from "@/components/ui";
import { api, ApiError, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { useMe, useOidcSession } from "@/lib/auth";
import { tr } from "@/lib/tr";

type OidcSettings = components["schemas"]["OidcSettings"];
const key = ["security", "oidc"] as const;

/** Instellingen → Inloggen via Authentik (OIDC). Alleen voor beheerders. */
export function OidcSettingsCard() {
  const q = useQuery({ queryKey: key, queryFn: async () => unwrap(await api.GET("/security/oidc")) });
  return (
    <Card title={tr("c.settings.oidcsettingscard.inloggen_via_authentik")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.settings.oidcsettingscard.een_knop_inloggen_met_authentik")}</p>
      {q.isError && <Alert>{tr("common.kon_de_instellingen_niet_laden")}</Alert>}
      {q.data && <Form key={q.data.updated_at ?? "nieuw"} initial={q.data} />}
    </Card>
  );
}

function Form({ initial }: { initial: OidcSettings }) {
  const qc = useQueryClient();
  const me = useMe();
  const viaOidc = useOidcSession();
  const totp = me.data?.user.totp_enabled ?? false;
  const [v, setV] = useState({
    enabled: initial.enabled,
    issuer: initial.issuer,
    client_id: initial.client_id,
    redirect_url: initial.redirect_url,
    button_label: initial.button_label,
    admin_group: initial.admin_group,
    viewer_group: initial.viewer_group,
    auto_create: initial.auto_create,
    link_by_username: false,
    trust_mfa: initial.trust_mfa,
    logout_at_provider: initial.logout_at_provider,
  });
  const [secret, setSecret] = useState("");
  const [clearSecret, setClearSecret] = useState(false);
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [test, setTest] = useState<{ ok: boolean; message: string } | null>(null);
  const set = <K extends keyof typeof v>(k: K, val: (typeof v)[K]) => setV((s) => ({ ...s, [k]: val }));

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      const auth = viaOidc && !confirm ? {} : totp ? { totp_code: confirm } : { password: confirm };
      unwrap(
        await api.PUT("/security/oidc", {
          body: { ...v, ...(secret ? { client_secret: secret } : {}), ...(clearSecret ? { clear_client_secret: true } : {}), ...auth },
        }),
      );
      setSecret("");
      setConfirm("");
      setClearSecret(false);
      await qc.invalidateQueries({ queryKey: key });
      await qc.invalidateQueries({ queryKey: ["auth", "oidc"] });
      toast(tr("c.settings.oidcsettingscard.inloggen_via_authentik_opgeslagen"));
    } catch (err) {
      if (err instanceof ApiError && err.code === "invalid_totp") setError(tr("common.deze_code_klopt_niet_of"));
      else if (err instanceof ApiError && err.code === "invalid_credentials") setError(tr("common.het_wachtwoord_klopt_niet"));
      else setError(err instanceof Error ? err.message : tr("c.settings.oidcsettingscard.opslaan_mislukte"));
    } finally {
      setBusy(false);
    }
  }

  async function runTest() {
    setTest(null);
    try {
      setTest(unwrap(await api.POST("/security/oidc/test", { body: { issuer: v.issuer } })));
    } catch (err) {
      setTest({ ok: false, message: err instanceof Error ? err.message : tr("c.settings.oidcsettingscard.test_mislukt") });
    }
  }

  const check = (id: string, k: "enabled" | "auto_create" | "link_by_username" | "trust_mfa" | "logout_at_provider", label: string, hint?: string) => (
    <label htmlFor={id} className="flex items-start gap-2 text-sm">
      <input id={id} type="checkbox" className="mt-0.5" checked={v[k]} onChange={(e) => set(k, e.target.checked)} />
      <span>
        {label}
        {hint && <span className="block text-xs text-slate-500 dark:text-slate-400">{hint}</span>}
      </span>
    </label>
  );

  return (
    <form onSubmit={submit} className="space-y-3">
      {error && <Alert>{error}</Alert>}
      <div className="rounded-md bg-slate-50 p-3 text-xs dark:bg-slate-800/60">
        <p className="font-medium">{tr("c.settings.oidcsettingscard.in_authentik_applications_providers_oaut")}</p>
        <p className="mt-1">
          {tr("c.settings.oidcsettingscard.redirect_uri_strict")}{" "}<code className="break-all select-all">{initial.effective_redirect_url}</code>
        </p>
        <p className="mt-1">
          {tr("c.settings.oidcsettingscard.scopes_openid_profile_email_profile")}</p>
      </div>
      {check("oidc-enabled", "enabled", tr("c.settings.oidcsettingscard.inloggen_via_authentik_aan"))}
      <Field label={tr("c.settings.oidcsettingscard.issuer")} htmlFor="oidc-issuer" hint={tr("c.settings.oidcsettingscard.de_openid_configuration_issuer_uit")}>
        <div className="flex gap-2">
          <Input id="oidc-issuer" value={v.issuer} onChange={(e) => set("issuer", e.target.value)} placeholder="https://…/application/o/clusterforge/" />
          <Button type="button" variant="secondary" onClick={() => void runTest()} disabled={!v.issuer}>
            {tr("common.test")}</Button>
        </div>
      </Field>
      {test && <Alert kind={test.ok ? "success" : "error"}>{test.message}</Alert>}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("c.settings.oidcsettingscard.client_id")} htmlFor="oidc-client">
          <Input id="oidc-client" value={v.client_id} onChange={(e) => set("client_id", e.target.value)} />
        </Field>
        <Field
          label={tr("c.settings.oidcsettingscard.client_secret")}
          htmlFor="oidc-secret"
          hint={initial.has_client_secret ? tr("c.settings.oidcsettingscard.er_staat_een_geheim_versleuteld") : tr("c.settings.oidcsettingscard.leeg_bij_een_publieke_client")}
        >
          <Input
            id="oidc-secret"
            type="password"
            autoComplete="off"
            value={secret}
            disabled={!initial.can_store_secret}
            placeholder={initial.can_store_secret ? "" : tr("c.settings.oidcsettingscard.cf_master_key_ontbreekt")}
            onChange={(e) => setSecret(e.target.value)}
          />
        </Field>
      </div>
      {initial.has_client_secret && (
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={clearSecret} onChange={(e) => setClearSecret(e.target.checked)} /> {" "}{tr("c.settings.oidcsettingscard.bewaard_geheim_wissen_publieke_client")}</label>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("c.settings.oidcsettingscard.groep_voor_beheerders")} htmlFor="oidc-admin" hint={tr("c.settings.oidcsettingscard.authentik_groep_rol_beheerder")}>
          <Input id="oidc-admin" value={v.admin_group} onChange={(e) => set("admin_group", e.target.value)} placeholder="clusterforge-admins" />
        </Field>
        <Field label={tr("c.settings.oidcsettingscard.groep_voor_kijkers")} htmlFor="oidc-viewer" hint={tr("c.settings.oidcsettingscard.wie_in_geen_van_beide")}>
          <Input id="oidc-viewer" value={v.viewer_group} onChange={(e) => set("viewer_group", e.target.value)} placeholder="clusterforge-viewers" />
        </Field>
      </div>
      <p className="text-sm text-slate-600 dark:text-slate-400">
        {tr("c.settings.oidcsettingscard.een_bestaand_account_koppelt_elke")}</p>
      {check("oidc-create", "auto_create", tr("c.settings.oidcsettingscard.nieuwe_gebruikers_meteen_een_account"))}
      {check(
        "oidc-trust",
        "trust_mfa",
        tr("c.settings.oidcsettingscard.authentik_dwingt_mfa_af"),
        tr("c.settings.oidcsettingscard.aan_elke_authentik_login_telt"),
      )}
      {check(
        "oidc-logout",
        "logout_at_provider",
        tr("c.settings.oidcsettingscard.bij_uitloggen_ook_uitloggen_bij"),
        tr("c.settings.oidcsettingscard.aan_na_een_login_via"),
      )}
      <details className="text-sm">
        <summary className="cursor-pointer text-slate-600 dark:text-slate-400">{tr("c.settings.oidcsettingscard.meer")}</summary>
        <div className="mt-2 grid gap-3 sm:grid-cols-2">
          <Field label={tr("c.settings.oidcsettingscard.tekst_op_de_knop")} htmlFor="oidc-label">
            <Input id="oidc-label" value={v.button_label} onChange={(e) => set("button_label", e.target.value)} />
          </Field>
          <Field label={tr("c.settings.oidcsettingscard.redirect_uri_vast")} htmlFor="oidc-redirect" hint={tr("c.settings.oidcsettingscard.leeg_afgeleid_van_het_adres")}>
            <Input id="oidc-redirect" value={v.redirect_url} onChange={(e) => set("redirect_url", e.target.value)} placeholder={initial.effective_redirect_url} />
          </Field>
        </div>
      </details>
      <div className="flex flex-wrap items-end gap-3 border-t border-slate-200 pt-3 dark:border-slate-800">
        {!viaOidc && (
          <div className="w-56">
            <Field label={totp ? tr("common.code_uit_de_app") : tr("common.je_wachtwoord")} htmlFor="oidc-confirm">
              <Input
                id="oidc-confirm"
                type={totp ? "text" : "password"}
                inputMode={totp ? "numeric" : undefined}
                autoComplete={totp ? "one-time-code" : "current-password"}
                required
                value={confirm}
                onChange={(e) => setConfirm(e.target.value)}
              />
            </Field>
          </div>
        )}
        <Button type="submit" disabled={busy || (!viaOidc && !confirm)}>
          {tr("common.opslaan")}</Button>
      </div>
    </form>
  );
}
