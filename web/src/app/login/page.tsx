"use client";

import { logoURL, useBranding } from "@/lib/branding";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "next/navigation";
import { useEffect, useState, type FormEvent } from "react";
import { Alert, Button, Input, Label } from "@/components/ui";
import { api, ApiError, setCsrfToken, unwrap } from "@/lib/api/client";
import { AccountSetup, RecoveryForm } from "@/components/auth/AccountRecovery";
import { meQueryKey, setupPending, useLogout, useMe } from "@/lib/auth";
import { useLocaleSync, useT } from "@/lib/i18n";
import { returnPath } from "@/lib/returnPath";

export default function LoginPage() {
  const router = useRouter();
  // Taal van de installatie (of de vorige sessie) ook vóór het inloggen, met <html lang>.
  useLocaleSync();
  const t = useT();
  const qc = useQueryClient();
  const me = useMe();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [needsCode, setNeedsCode] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [recovering, setRecovering] = useState(false);
  const logout = useLogout();
  const pending = me.data ? setupPending(me.data) : false;
  // Inloggen via Authentik (OIDC); de lokale login blijft de noodweg.
  const oidc = useQuery({
    queryKey: ["auth", "oidc"],
    queryFn: async () => unwrap(await api.GET("/auth/oidc")),
    staleTime: 60_000,
    retry: false,
  });
  const oidcOn = oidc.data?.enabled ?? false;
  const [showLocalClicked, setShowLocal] = useState(false);
  // Backlog 332: antwoordt Authentik niet, dan meteen de lokale login.
  const authentikDown = oidcOn && oidc.data?.reachable === false;
  const showLocal = showLocalClicked || authentikDown;
  const [oidcError, setOidcError] = useState<string | null>(null);

  // Kwam je hier vanaf een andere pagina, dan was je sessie verlopen.
  const [expired, setExpired] = useState(false);
  // Weigerde Authentik omdat het account al bestaat, dan na het lokaal
  // aanmelden meteen naar Authentik koppelen.
  const naarKoppelen = !!oidcError && /koppel/i.test(oidcError);
  const naLogin = () => (naarKoppelen ? "/instellingen#authentik-koppelen" : returnPath(window.location.search));
  useEffect(() => {
    // Na een reset eerst een nieuw wachtwoord en een nieuwe TOTP.
    if (me.data && !setupPending(me.data)) router.replace(naarKoppelen ? "/instellingen#authentik-koppelen" : returnPath(window.location.search));
  }, [me.data, router, naarKoppelen]);
  useEffect(() => {
    // Alleen in de browser leesbaar; bij de statische export is er geen URL.
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setExpired(new URLSearchParams(window.location.search).has("terug"));
    const fout = new URLSearchParams(window.location.search).get("oidc_fout");
    setOidcError(fout);
    // Backlog 294: Authentik geweigerd, dan meteen de lokale login.
    if (fout) setShowLocal(true);
  }, []);

  function startOidc() {
    const terug = returnPath(window.location.search);
    // Een API-redirect naar Authentik, geen Next.js-pagina.
    // eslint-disable-next-line @next/next/no-location-assign-relative-destination
    window.location.assign(`${window.location.origin}/api/v1/auth/oidc/start?terug=${encodeURIComponent(terug)}`);
  }

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const res = unwrap(
        await api.POST("/auth/login", {
          body: { username, password, ...(needsCode ? { totp_code: code } : {}) },
        }),
      );
      setCsrfToken(res.csrf_token);
      qc.setQueryData(meQueryKey, res);
      setPassword("");
      if (!setupPending(res)) router.replace(naLogin());
    } catch (err) {
      if (err instanceof ApiError && err.code === "totp_required") {
        setNeedsCode(true);
      } else if (err instanceof ApiError && err.code === "invalid_totp") {
        setError(t("login.error.invalidCode"));
        setCode("");
      } else if (err instanceof ApiError && err.code === "invalid_credentials") {
        setError(t("login.error.credentials"));
      } else if (err instanceof ApiError && err.code === "timeout") {
        setError(t("login.error.timeout"));
      } else if (err instanceof ApiError && err.code === "login_blocked") {
        // Backlog 13: de server zegt hoe lang en voor wie.
        setError(err.message.charAt(0).toUpperCase() + err.message.slice(1) + ".");
      } else if (err instanceof ApiError && err.status === 429) {
        setError(t("login.error.tooMany"));
      } else {
        setError(err instanceof Error ? err.message : t("login.error.failed"));
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="flex min-h-screen items-center justify-center px-4">
      <title>{`${t("login.title")} · ClusterForge`}</title>
      <div className="cf-panel cf-login w-full max-w-sm">
        <div className="mb-8 text-center">
          <Logo />
          <h1 className="mt-3 text-xl font-semibold">{t("login.heading")}</h1>
        </div>
        {pending && me.data ? (
          <AccountSetup mustChangePassword={me.data.user.must_change_password} onLogout={logout} />
        ) : recovering ? (
          <RecoveryForm initial={username} onBack={() => setRecovering(false)} />
        ) : (
        <form
          onSubmit={onSubmit}
          className="space-y-4 rounded-lg border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900"
        >
          {oidcError && (
            <Alert>
              {t("login.oidc.failed", { error: oidcError })}
              <span className="mt-1 block">
                {naarKoppelen
                  ? t("login.oidc.thenLink")
                  : t("login.oidc.localAlways")}
              </span>
            </Alert>
          )}
          {authentikDown && !oidcError && (
            <Alert kind="info">
              {t("login.oidc.down")}
            </Alert>
          )}
          {error && <Alert>{error}</Alert>}
          {!error && !oidcError && expired && <Alert kind="info">{t("login.expired")}</Alert>}
          {oidcOn && !needsCode && (
            <>
              <Button type="button" className="w-full" onClick={startOidc}>
                {oidc.data?.button_label || t("login.oidc.button")}
              </Button>
              {!showLocal && (
                <button
                  type="button"
                  className="block w-full text-center text-sm text-slate-500 hover:underline dark:text-slate-400"
                  onClick={() => setShowLocal(true)}
                >
                  {t("login.local.show")}
                </button>
              )}
            </>
          )}
          {oidcOn && !showLocal && !needsCode ? null : !needsCode ? (
            <>
              {oidcOn && <p className="border-t border-slate-200 pt-3 text-xs text-slate-500 dark:border-slate-800 dark:text-slate-400">{t("login.local.hint")}</p>}
              <div>
                <Label htmlFor="username">{t("login.username")}</Label>
                <Input
                  id="username"
                  autoComplete="username"
                  autoFocus={!oidcOn}
                  required
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                />
              </div>
              <div>
                <Label htmlFor="password">{t("login.password")}</Label>
                <Input
                  id="password"
                  type="password"
                  autoComplete="current-password"
                  required
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                />
              </div>
            </>
          ) : (
            <div>
              <Label htmlFor="code">{t("login.code")}</Label>
              <Input
                id="code"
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
          )}
          {(!oidcOn || showLocal || needsCode) && (
            <Button type="submit" disabled={busy} className="w-full" variant={oidcOn && !needsCode ? "secondary" : undefined}>
              {busy ? t("login.busy") : needsCode ? t("login.confirm") : t("login.submit")}
            </Button>
          )}
          {needsCode && (
            <Button
              type="button"
              variant="ghost"
              className="w-full"
              onClick={() => {
                setNeedsCode(false);
                setCode("");
                setError(null);
              }}
            >
              {t("login.back")}
            </Button>
          )}
          {!needsCode && (!oidcOn || showLocal) && (
            <button
              type="button"
              className="block w-full text-center text-sm text-brand-600 hover:underline dark:text-brand-400"
              onClick={() => {
                setError(null);
                setRecovering(true);
              }}
            >
              {t("login.forgot")}
            </button>
          )}
          {needsCode && (
            <button
              type="button"
              className="block w-full text-center text-sm text-brand-600 hover:underline dark:text-brand-400"
              onClick={() => {
                setError(null);
                setNeedsCode(false);
                setCode("");
                setRecovering(true);
              }}
            >
              {t("login.lostApp")}
            </button>
          )}
        </form>
        )}
      </div>
    </main>
  );
}

function Logo() {
  // The logo of the house style, when there is one.
  const src = logoURL(useBranding().data);
  if (src) {
    // eslint-disable-next-line @next/next/no-img-element -- static export, served by the server itself
    return <img src={src} alt="" className="mx-auto h-16 w-auto max-w-56 object-contain" />;
  }
  return (
    <div className="mx-auto flex h-12 w-12 items-center justify-center rounded-xl bg-brand-600 text-white">
      <svg viewBox="0 0 24 24" className="h-7 w-7" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
        <rect x="3" y="4" width="18" height="5" rx="1.5" />
        <rect x="3" y="15" width="18" height="5" rx="1.5" />
        <path d="M7 9v6M17 9v6" />
      </svg>
    </div>
  );
}
