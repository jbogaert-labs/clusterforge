"use client";

import { useQueryClient } from "@tanstack/react-query";
import { Tile, TileGrid, ViewToggle, openTileOf } from "@/components/Tiles";
import QRCode from "qrcode";
import { TotpKey } from "@/components/auth/TotpKey";
import { useState, type FormEvent } from "react";
import { AssistantSettingsCard } from "@/components/assistant/AssistantSettings";
import { AgentUpgradeSettingsCard } from "@/components/inventory/AgentUpgrades";
import { ApiTokensCard } from "@/components/settings/ApiTokensCard";
import { SessionsCard } from "@/components/settings/SessionsCard";
import { DocsTargetCard } from "@/components/docs/DocsTargetCard";
import { SelfLocationCard } from "@/components/risk/SelfLocationCard";
import { Alert, Button, Card, Input, Label, PageHeader } from "@/components/ui";
import { api, ApiError, unwrap } from "@/lib/api/client";
import { meQueryKey, prod2FAKey, useMe, useOidcSession, useProd2FA } from "@/lib/auth";
import { useIsAdmin } from "@/lib/inventory";
import { useTheme, type Theme } from "@/lib/theme";
import { AgentEndpointsCard } from "@/components/settings/AgentEndpointsCard";
import { PublishSettingsCard } from "@/components/settings/PublishSettingsCard";
import { DiskWatchSettingsCard } from "@/components/settings/DiskWatchSettingsCard";
import { NotifyCard } from "@/components/settings/NotifyCard";
import { SyslogCard } from "@/components/settings/SyslogCard";
import { StorageCard } from "@/components/settings/StorageCard";
import { LoginBlocksCard } from "@/components/settings/LoginBlocksCard";
import { SelfHostCard } from "@/components/settings/SelfHostCard";
import { SlowRoutesCard } from "@/components/settings/SlowRoutesCard";
import { OidcSettingsCard } from "@/components/settings/OidcSettingsCard";
import { AuthentikLinkCard } from "@/components/settings/AuthentikLinkCard";
import { AccountsCard } from "@/components/settings/AccountsCard";
import { PluginsCard } from "@/components/settings/PluginsCard";
import { LanguageCard } from "@/components/settings/LanguageCard";
import { BrandingCard } from "@/components/settings/BrandingCard";
import { usePluginOff } from "@/lib/plugins";
import { tr } from "@/lib/tr";

const sections: { id: string; label: string; admin?: boolean }[] = [
  { id: "tweestap", label: tr("p.instellingen.tweestapsverificatie") },
  { id: "prod-2fa", label: tr("p.instellingen.prodacties") },
  { id: "authentik", label: tr("p.instellingen.inloggen_via_authentik") },
  { id: "accounts", label: tr("p.instellingen.accounts") },
  { id: "login-blokkades", label: tr("p.instellingen.login_blokkades") },
  { id: "wachtwoord", label: tr("common.wachtwoord") },
  { id: "sessies", label: tr("common.sessies") },
  { id: "taal", label: tr("p.instellingen.taal_language") },
  { id: "weergave", label: tr("p.instellingen.weergave") },
  { id: "huisstijl", label: tr("p.instellingen.huisstijl"), admin: true },
  { id: "assistent", label: tr("common.assistent") },
  { id: "documentatie-github", label: tr("p.instellingen.documentatie_naar_github") },
  { id: "plugins", label: tr("p.instellingen.plugins") },
  { id: "clusterforge-zelf", label: tr("p.instellingen.clusterforge_zelf_bijwerken_cluster") },
  { id: "locatie", label: tr("p.instellingen.locatie_van_clusterforge") },
  { id: "agents-bijwerken", label: tr("p.instellingen.agents_bijwerken") },
  { id: "schijfbewaking", label: tr("p.instellingen.schijfbewaking") },
  { id: "syslog", label: tr("p.instellingen.logboek_naar_syslog") },
  { id: "dashboard-api", label: tr("p.instellingen.dashboard_api") },
  { id: "publicatie", label: tr("p.instellingen.domeinen_en_publicatie") },
];

export default function SettingsPage() {
  const isAdmin = useIsAdmin();
  const pluginOff = usePluginOff();
  return (
    <div className="space-y-6">
      <PageHeader title={tr("common.instellingen")} description={tr("p.instellingen.je_eigen_account_bovenaan_daaronder")} />
      <nav aria-label={tr("p.instellingen.onderdelen")} className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
        {sections.filter((s) => isAdmin || !s.admin).map((s) => (
          <a key={s.id} href={`#${s.id}`} onClick={(e) => openTileOf(e, s.id)} className="text-brand-700 hover:underline dark:text-sky-300">
            {s.label}
          </a>
        ))}
        <span className="ml-auto">
          <ViewToggle />
        </span>
      </nav>
      <TileGrid>
        <Tile>
          <div id="tweestap" className="scroll-mt-20">
            <TotpCard />
          </div>
        </Tile>
        {isAdmin && (
          <Tile>
            <div id="prod-2fa" className="scroll-mt-20">
              <Prod2FACard />
            </div>
          </Tile>
        )}
        {isAdmin && (
          <Tile wide>
            <div id="authentik" className="scroll-mt-20">
              <OidcSettingsCard />
            </div>
          </Tile>
        )}
        <Tile wide={isAdmin}>
          <div id="accounts" className="scroll-mt-20">
            <AccountsCard />
          </div>
        </Tile>
        {isAdmin && (
          <Tile>
            <div id="login-blokkades" className="scroll-mt-20">
              <LoginBlocksCard />
            </div>
          </Tile>
        )}
        <Tile>
          <div id="wachtwoord" className="scroll-mt-20">
            <PasswordCard />
          </div>
        </Tile>
        <Tile>
          <div id="authentik-koppelen" className="scroll-mt-20">
            <AuthentikLinkCard />
          </div>
        </Tile>
        <Tile>
          <div id="sessies" className="scroll-mt-20">
            <SessionsCard />
          </div>
        </Tile>
        <Tile>
          <div id="taal" className="scroll-mt-20">
            <LanguageCard isAdmin={isAdmin} />
          </div>
        </Tile>
        <Tile>
          <div id="weergave" className="scroll-mt-20">
            <AppearanceCard />
          </div>
        </Tile>
        {isAdmin && (
          <Tile wide>
            <div id="huisstijl" className="scroll-mt-20">
              <BrandingCard />
            </div>
          </Tile>
        )}
        <Tile>
          <div id="assistent" className="scroll-mt-20">
            <AssistantSettingsCard isAdmin={isAdmin} />
          </div>
        </Tile>
        <Tile>
          <div id="documentatie-github" className="scroll-mt-20">
            <DocsTargetCard isAdmin={isAdmin} />
          </div>
        </Tile>
        <Tile wide>
          <div id="plugins" className="scroll-mt-20">
            <PluginsCard isAdmin={isAdmin} />
          </div>
        </Tile>
        <Tile wide>
          <div id="clusterforge-zelf" className="scroll-mt-20">
            <SelfHostCard isAdmin={isAdmin} />
            {isAdmin && (
              <div className="mt-6">
                <SlowRoutesCard />
              </div>
            )}
          </div>
        </Tile>
        <Tile>
          <div id="locatie" className="scroll-mt-20">
            <SelfLocationCard isAdmin={isAdmin} />
          </div>
        </Tile>
        <Tile>
          <div id="agents-bijwerken" className="scroll-mt-20">
            <AgentUpgradeSettingsCard isAdmin={isAdmin} />
          </div>
        </Tile>
        <Tile wide>
          <div id="meldingen" className="scroll-mt-20">
            <NotifyCard isAdmin={isAdmin} />
          </div>
        </Tile>
        {isAdmin && (
          <Tile>
            <div id="syslog" className="scroll-mt-20">
              <SyslogCard isAdmin={isAdmin} />
            </div>
          </Tile>
        )}
        {isAdmin && (
          <Tile>
            <div id="opslag" className="scroll-mt-20">
              <StorageCard />
            </div>
          </Tile>
        )}
        <Tile>
          <div id="schijfbewaking" className="scroll-mt-20">
            <DiskWatchSettingsCard isAdmin={isAdmin} />
          </div>
        </Tile>
        <Tile>
          <div id="adres-voor-agents" className="scroll-mt-20">
            <AgentEndpointsCard isAdmin={isAdmin} />
          </div>
        </Tile>
        <Tile>
          <div id="dashboard-api" className="scroll-mt-20">
            <ApiTokensCard isAdmin={isAdmin} />
          </div>
        </Tile>
        {!pluginOff("/publicatie") && (
          <Tile wide>
            <div id="publicatie" className="scroll-mt-20">
              <PublishSettingsCard isAdmin={isAdmin} />
            </div>
          </Tile>
        )}
      </TileGrid>
    </div>
  );
}

// AppearanceCard kiest het thema; de keuze geldt voor deze browser.
function AppearanceCard() {
  const [theme, setTheme] = useTheme();
  const opts: { v: Theme; label: string }[] = [
    { v: "system", label: tr("p.instellingen.zoals_het_systeem") },
    { v: "light", label: tr("p.instellingen.licht") },
    { v: "dark", label: tr("p.instellingen.donker") },
  ];
  return (
    <Card title={tr("p.instellingen.weergave")}>
      <fieldset>
        <legend className="mb-2 text-sm text-slate-600 dark:text-slate-400">
          {tr("p.instellingen.thema_van_de_interface_voor")}{" "}
          <kbd className="rounded border border-slate-300 px-1 text-xs dark:border-slate-700">Ctrl K</kbd> {" "}{tr("p.instellingen.of")}{" "}
          <kbd className="rounded border border-slate-300 px-1 text-xs dark:border-slate-700">/</kbd>.
        </legend>
        <div className="flex flex-wrap gap-2">
          {opts.map((o) => (
            <label
              key={o.v}
              className={`cursor-pointer rounded-md border px-3 py-2 text-sm ${
                theme === o.v
                  ? "border-brand-500 bg-brand-50 font-medium text-brand-700 dark:bg-slate-800 dark:text-white"
                  : "border-slate-300 dark:border-slate-700"
              }`}
            >
              <input type="radio" name="theme" value={o.v} checked={theme === o.v} onChange={() => setTheme(o.v)} className="sr-only" />
              {o.label}
            </label>
          ))}
        </div>
      </fieldset>
    </Card>
  );
}

function errorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.code === "invalid_totp") return tr("common.deze_code_klopt_niet_of");
    if (err.code === "invalid_credentials") return tr("common.het_wachtwoord_klopt_niet");
    return err.message;
  }
  return tr("common.er_ging_iets_mis");
}

function TotpCard() {
  const me = useMe();
  const qc = useQueryClient();
  const [setup, setSetup] = useState<{ secret: string; qr: string; url: string } | null>(null);
  const [code, setCode] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const enabled = me.data?.user.totp_enabled ?? false;
  const viaOidc = useOidcSession();

  // The server asks who you are first: the password, or for a session through
  // Authentik the window of ReauthDialog when the sign-in is not recent.
  async function begin(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setDone(null);
    setBusy(true);
    try {
      const res = unwrap(await api.POST("/auth/totp/setup", { body: viaOidc ? {} : { password } }));
      setPassword("");
      setSetup({ secret: res.secret, qr: await QRCode.toDataURL(res.otpauth_url, { margin: 1, width: 192 }), url: res.otpauth_url });
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  async function confirm(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      unwrap(await api.POST("/auth/totp/enable", { body: { code } }));
      setSetup(null);
      setCode("");
      setDone(tr("p.instellingen.tweestapsverificatie_staat_aan_vanaf_nu"));
      await qc.invalidateQueries({ queryKey: meQueryKey });
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  async function disable(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      unwrap(await api.POST("/auth/totp/disable", { body: { password, code } }));
      setPassword("");
      setCode("");
      setDone(tr("p.instellingen.tweestapsverificatie_staat_uit"));
      await qc.invalidateQueries({ queryKey: meQueryKey });
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title={tr("p.instellingen.tweestapsverificatie_totp")}>
      <div className="space-y-4">
        {error && <Alert>{error}</Alert>}
        {done && <Alert kind="success">{done}</Alert>}
        {!enabled && !setup && (
          <form onSubmit={begin} className="space-y-4">
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {tr("p.instellingen.gebruik_een_authenticator_app_zoals")}</p>
            {!viaOidc && (
              <div className="max-w-xs">
                <Label htmlFor="totp-password">{tr("common.je_wachtwoord")}</Label>
                <Input
                  id="totp-password"
                  type="password"
                  autoComplete="current-password"
                  required
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                />
              </div>
            )}
            <Button type="submit" disabled={busy}>
              {tr("common.instellen")}</Button>
          </form>
        )}
        {!enabled && setup && (
          <form onSubmit={confirm} className="space-y-4">
            <div className="flex flex-col gap-4 sm:flex-row sm:items-start">
              {/* eslint-disable-next-line @next/next/no-img-element -- data-URL, geen optimalisatie nodig */}
              <img src={setup.qr} alt={tr("p.instellingen.qr_code_voor_je_authenticator")} className="h-48 w-48 rounded bg-white p-1" />
              <div className="space-y-2 text-sm">
                <p>{tr("p.instellingen.scan_de_qr_code_of")}</p>
                <TotpKey secret={setup.secret} url={setup.url} />
              </div>
            </div>
            <div className="max-w-48">
              <Label htmlFor="totp-code">{tr("common.code_uit_de_app")}</Label>
              <Input
                id="totp-code"
                inputMode="numeric"
                autoComplete="one-time-code"
                pattern="[0-9]{6}"
                maxLength={6}
                required
                value={code}
                onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
                className="font-mono tracking-widest"
              />
            </div>
            <Button type="submit" disabled={busy}>
              {tr("p.instellingen.activeren")}</Button>
          </form>
        )}
        {enabled && (
          <form onSubmit={disable} className="space-y-4">
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {tr("p.instellingen.tweestapsverificatie_staat_aan_uitzetten")}</p>
            <div className="grid gap-4 sm:grid-cols-2">
              <div>
                <Label htmlFor="disable-password">{tr("common.wachtwoord")}</Label>
                <Input
                  id="disable-password"
                  type="password"
                  autoComplete="current-password"
                  required
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                />
              </div>
              <div>
                <Label htmlFor="disable-code">{tr("common.code_uit_de_app")}</Label>
                <Input
                  id="disable-code"
                  inputMode="numeric"
                  pattern="[0-9]{6}"
                  maxLength={6}
                  required
                  value={code}
                  onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
                  className="font-mono tracking-widest"
                />
              </div>
            </div>
            <Button type="submit" variant="secondary" disabled={busy}>
              {tr("common.uitzetten")}</Button>
          </form>
        )}
      </div>
    </Card>
  );
}

// Prod2FACard zet de eis van tweestapsverificatie voor acties op prod aan
// of uit, voor heel de installatie. Het intikken van de clusternaam blijft.
function Prod2FACard() {
  const me = useMe();
  const q = useProd2FA();
  const qc = useQueryClient();
  const [secret, setSecret] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const totp = me.data?.user.totp_enabled ?? false;
  const viaOidc = useOidcSession();
  const on = q.data?.required ?? true;

  async function save(required: boolean) {
    setError(null);
    setBusy(true);
    try {
      const body = required || viaOidc ? { required } : totp ? { required, totp_code: secret } : { required, password: secret };
      unwrap(await api.PUT("/security/prod-2fa", { body }));
      setSecret("");
      await qc.invalidateQueries({ queryKey: prod2FAKey });
      await qc.invalidateQueries({ queryKey: ["attention"] });
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title={tr("p.instellingen.tweestapsverificatie_voor_prodacties")}>
      <div className="space-y-4 text-sm">
        {error && <Alert>{error}</Alert>}
        <p className="text-slate-600 dark:text-slate-400">
          {on
            ? tr("p.instellingen.aan_op_een_prodcluster_kan")
            : tr("p.instellingen.uit_op_een_prodcluster_volstaat")}
        </p>
        <p className="text-slate-600 dark:text-slate-400">
          {tr("p.instellingen.wie_via_authentik_inlogt_gebruikt")}</p>
        {on ? (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void save(false);
            }}
            className="flex flex-wrap items-end gap-3"
          >
            {!viaOidc && (
            <div className="w-56">
              <Label htmlFor="prod2fa-secret">{totp ? tr("common.code_uit_de_app") : tr("common.je_wachtwoord")}</Label>
              <Input
                id="prod2fa-secret"
                type={totp ? "text" : "password"}
                inputMode={totp ? "numeric" : undefined}
                autoComplete={totp ? "one-time-code" : "current-password"}
                required
                value={secret}
                onChange={(e) => setSecret(e.target.value)}
              />
            </div>
            )}
            <Button type="submit" variant="secondary" disabled={busy || (!viaOidc && !secret)}>
              {tr("common.uitzetten")}</Button>
          </form>
        ) : (
          <Button onClick={() => void save(true)} disabled={busy}>
            {tr("common.weer_aanzetten")}</Button>
        )}
      </div>
    </Card>
  );
}

function PasswordCard() {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [repeat, setRepeat] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  const [busy, setBusy] = useState(false);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setDone(false);
    if (next !== repeat) {
      setError(tr("p.instellingen.de_nieuwe_wachtwoorden_komen_niet"));
      return;
    }
    setBusy(true);
    try {
      unwrap(await api.POST("/auth/password", { body: { current_password: current, new_password: next } }));
      setCurrent("");
      setNext("");
      setRepeat("");
      setDone(true);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title={tr("p.instellingen.wachtwoord_wijzigen")}>
      <form onSubmit={onSubmit} className="space-y-4">
        {error && <Alert>{error}</Alert>}
        {done && <Alert kind="success">{tr("p.instellingen.wachtwoord_gewijzigd_andere_sessies_zijn")}</Alert>}
        <div className="grid gap-4 sm:grid-cols-3">
          <div>
            <Label htmlFor="current">{tr("p.instellingen.huidig_wachtwoord")}</Label>
            <Input
              id="current"
              type="password"
              autoComplete="current-password"
              required
              value={current}
              onChange={(e) => setCurrent(e.target.value)}
            />
          </div>
          <div>
            <Label htmlFor="new">{tr("common.nieuw_wachtwoord")}</Label>
            <Input
              id="new"
              type="password"
              autoComplete="new-password"
              minLength={12}
              required
              value={next}
              onChange={(e) => setNext(e.target.value)}
            />
          </div>
          <div>
            <Label htmlFor="repeat">{tr("p.instellingen.herhaal_nieuw_wachtwoord")}</Label>
            <Input
              id="repeat"
              type="password"
              autoComplete="new-password"
              minLength={12}
              required
              value={repeat}
              onChange={(e) => setRepeat(e.target.value)}
            />
          </div>
        </div>
        <p className="text-xs text-slate-500">{tr("p.instellingen.minstens_12_tekens")}</p>
        <Button type="submit" disabled={busy}>
          {tr("common.wijzigen")}</Button>
      </form>
    </Card>
  );
}
