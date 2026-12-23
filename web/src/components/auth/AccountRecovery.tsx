"use client";

import { useQueryClient } from "@tanstack/react-query";
import QRCode from "qrcode";
import { useEffect, useState, type FormEvent } from "react";
import { TotpKey } from "@/components/auth/TotpKey";
import { Alert, Button, Input, Label } from "@/components/ui";
import { api, ApiError, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { meQueryKey } from "@/lib/auth";
import { tr, fmtLocale } from "@/lib/tr";

type RecoveryHelp = components["schemas"]["RecoveryHelp"];

const box = "space-y-4 rounded-lg border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900";

// RecoveryForm is "Wachtwoord vergeten of kan niet inloggen?": wie zijn
// login invult, krijgt een herstelcode voor de beheerder. Elke invoer krijgt
// dezelfde bevestiging, of het account nu bestaat of niet.
export function RecoveryForm({ initial, onBack }: { initial: string; onBack: () => void }) {
  const [username, setUsername] = useState(initial);
  const [help, setHelp] = useState<RecoveryHelp | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      setHelp(unwrap(await api.POST("/auth/recovery", { body: { username: username.trim() } })));
    } catch (err) {
      if (err instanceof ApiError && err.status === 429) setError(tr("c.auth.accountrecovery.te_veel_aanvragen_probeer_het"));
      else setError(err instanceof Error ? err.message : tr("common.er_ging_iets_mis"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className={box}>
      <h2 className="text-base font-semibold">{tr("c.auth.accountrecovery.wachtwoord_vergeten_of_kan_niet")}</h2>
      {error && <Alert>{error}</Alert>}
      {!help ? (
        <form onSubmit={onSubmit} className="space-y-4">
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {tr("c.auth.accountrecovery.vul_je_login_in_je")}</p>
          <div>
            <Label htmlFor="recover-username">{tr("c.auth.accountrecovery.gebruikersnaam_of_e_mailadres")}</Label>
            <Input
              id="recover-username"
              autoComplete="username"
              autoFocus
              required
              maxLength={128}
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
          </div>
          <Button type="submit" disabled={busy} className="w-full">
            {busy ? tr("common.bezig_3") : tr("c.auth.accountrecovery.herstelcode_aanvragen")}
          </Button>
        </form>
      ) : (
        <div className="space-y-4 text-sm">
          <Alert kind="success">
            {tr("c.auth.accountrecovery.je_aanvraag_is_ontvangen_als")}</Alert>
          <div className="space-y-1">
            <p className="font-medium">{tr("c.auth.accountrecovery.je_herstelcode")}</p>
            <CommandLine text={help.code} large />
            <p className="text-xs text-slate-500 dark:text-slate-400">
              {tr("c.auth.accountrecovery.geldig_tot")}{" "}{new Date(help.expires_at).toLocaleString(fmtLocale(), { dateStyle: "short", timeStyle: "short" })}{tr("c.auth.accountrecovery.een_keer_te_gebruiken")}</p>
          </div>
          <p className="font-medium">{tr("c.auth.accountrecovery.geef_deze_code_aan_je")}</p>
          {help.commands.map((c) => (
            <div key={c.command} className="space-y-1">
              <p className="text-xs text-slate-500 dark:text-slate-400">{c.label}</p>
              <CommandLine text={c.command} />
            </div>
          ))}
          <p className="text-slate-600 dark:text-slate-400">
            {tr("c.auth.accountrecovery.je_beheerder_krijgt_dan_een", { ttl_minutes: help.ttl_minutes })}</p>
        </div>
      )}
      <Button type="button" variant="ghost" className="w-full" onClick={onBack}>
        {tr("c.auth.accountrecovery.terug_naar_inloggen")}</Button>
    </div>
  );
}

function CommandLine({ text, large = false }: { text: string; large?: boolean }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="flex items-start gap-2 rounded-md bg-slate-900 p-2 text-slate-100">
      <code className={`min-w-0 flex-1 break-words font-mono ${large ? "text-base font-semibold leading-6" : "text-xs leading-5"}`}>{text}</code>
      <button
        type="button"
        className="shrink-0 rounded px-2 py-0.5 text-xs text-slate-300 hover:bg-slate-700"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(text);
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          } catch {
            // Geen klembord (http zonder TLS): selecteren en kopiëren kan nog.
          }
        }}
      >
        {copied ? tr("c.auth.accountrecovery.gekopieerd") : tr("c.auth.accountrecovery.kopieer")}
      </button>
    </div>
  );
}

function errorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.code === "invalid_totp") return tr("c.auth.accountrecovery.deze_code_klopt_niet_of");
    if (err.status === 429) return tr("c.auth.accountrecovery.te_veel_pogingen_probeer_het");
    return err.message;
  }
  return err instanceof Error ? err.message : tr("common.er_ging_iets_mis");
}

// AccountSetup is de verplichte stap na een reset: eerst een nieuw
// wachtwoord, dan een nieuwe tweestapsverificatie. Pas daarna kan de
// gebruiker verder.
export function AccountSetup({
  mustChangePassword,
  onLogout,
}: {
  mustChangePassword: boolean;
  onLogout: () => void;
}) {
  // After a reset the password comes first (step 1 of 2). A new account
  // only sets up two-factor authentication, so it gets no step count.
  const [afterPassword, setAfterPassword] = useState(mustChangePassword);
  if (mustChangePassword && !afterPassword) setAfterPassword(true);
  return (
    <div className={box}>
      {mustChangePassword ? <NewPassword /> : <NewTotp afterReset={afterPassword} />}
      <Button type="button" variant="ghost" className="w-full" onClick={onLogout}>
        {tr("c.auth.accountrecovery.uitloggen")}</Button>
    </div>
  );
}

function NewPassword() {
  const qc = useQueryClient();
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (pw !== pw2) {
      setError(tr("c.auth.accountrecovery.de_wachtwoorden_komen_niet_overeen"));
      return;
    }
    setBusy(true);
    try {
      unwrap(await api.POST("/auth/reset/password", { body: { new_password: pw } }));
      await qc.invalidateQueries({ queryKey: meQueryKey });
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={onSubmit} className="space-y-4">
      <h2 className="text-base font-semibold">{tr("c.auth.accountrecovery.stap_1_van_2_nieuw")}</h2>
      <p className="text-sm text-slate-600 dark:text-slate-400">
        {tr("c.auth.accountrecovery.je_account_is_hersteld_met")}</p>
      {error && <Alert>{error}</Alert>}
      <div>
        <Label htmlFor="new-password">{tr("c.auth.accountrecovery.nieuw_wachtwoord")}</Label>
        <Input id="new-password" type="password" autoComplete="new-password" autoFocus required minLength={12} value={pw} onChange={(e) => setPw(e.target.value)} />
      </div>
      <div>
        <Label htmlFor="new-password-2">{tr("c.auth.accountrecovery.herhaal_het_wachtwoord")}</Label>
        <Input id="new-password-2" type="password" autoComplete="new-password" required minLength={12} value={pw2} onChange={(e) => setPw2(e.target.value)} />
      </div>
      <Button type="submit" disabled={busy} className="w-full">
        {busy ? tr("common.bezig_3") : tr("c.auth.accountrecovery.wachtwoord_instellen")}
      </Button>
    </form>
  );
}

function NewTotp({ afterReset }: { afterReset: boolean }) {
  const qc = useQueryClient();
  const [setup, setSetup] = useState<{ secret: string; qr: string; url: string } | null>(null);
  const [code, setCode] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let stop = false;
    (async () => {
      try {
        const res = unwrap(await api.POST("/auth/totp/setup"));
        const qr = await QRCode.toDataURL(res.otpauth_url, { margin: 1, width: 192 });
        if (!stop) setSetup({ secret: res.secret, qr, url: res.otpauth_url });
      } catch (err) {
        if (!stop) setError(errorText(err));
      }
    })();
    return () => {
      stop = true;
    };
  }, []);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      unwrap(await api.POST("/auth/totp/enable", { body: { code } }));
      await qc.invalidateQueries({ queryKey: meQueryKey });
    } catch (err) {
      setError(errorText(err));
      setCode("");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={onSubmit} className="space-y-4">
      <h2 className="text-base font-semibold">
        {afterReset ? tr("c.auth.accountrecovery.stap_2_van_2_tweestapsverificatie") : tr("c.auth.accountrecovery.nieuw_titel")}
      </h2>
      <p className="text-sm text-slate-600 dark:text-slate-400">
        {afterReset ? tr("c.auth.accountrecovery.je_oude_tweestapsverificatie_is_uitgesch") : tr("c.auth.accountrecovery.nieuw_uitleg")}
      </p>
      {error && <Alert>{error}</Alert>}
      {setup ? (
        <>
          {/* eslint-disable-next-line @next/next/no-img-element -- data-URL, geen optimalisatie nodig */}
          <img src={setup.qr} alt={tr("c.auth.accountrecovery.qr_code_voor_je_authenticator")} className="mx-auto h-48 w-48 rounded bg-white p-1" />
          <TotpKey secret={setup.secret} url={setup.url} />
          <div>
            <Label htmlFor="setup-code">{tr("c.auth.accountrecovery.code_uit_de_app")}</Label>
            <Input
              id="setup-code"
              inputMode="numeric"
              autoComplete="one-time-code"
              pattern="[0-9]{6}"
              maxLength={6}
              autoFocus
              required
              value={code}
              onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
              className="text-center font-mono text-lg tracking-[0.4em]"
            />
          </div>
          <Button type="submit" disabled={busy} className="w-full">
            {busy ? tr("common.bezig_3") : tr("c.auth.accountrecovery.bevestigen_en_verder")}
          </Button>
        </>
      ) : (
        !error && <p className="text-sm text-slate-500">{tr("common.bezig_3")}</p>
      )}
    </form>
  );
}
