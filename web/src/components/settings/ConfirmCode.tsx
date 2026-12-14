"use client";

import { Field, Input } from "@/components/ui";
import { useMe, useOidcSession } from "@/lib/auth";
import { useT } from "@/lib/i18n";

// ConfirmCode vraagt de code van tweestapsverificatie, of zonder het
// wachtwoord. Via Authentik: geen veld, ClusterForge laat zo nodig opnieuw
// aanmelden.
export function ConfirmCode({ value, onChange, id = "self-confirm" }: { value: string; onChange: (v: string) => void; id?: string }) {
  const me = useMe();
  const t = useT();
  const viaOidc = useOidcSession();
  const totp = me.data?.user.totp_enabled ?? false;
  if (viaOidc) return <p className="text-xs text-slate-500 dark:text-slate-400">{t("confirm.viaAuthentik")}</p>;
  return (
    <Field label={totp ? t("confirm.totp") : t("confirm.password")} htmlFor={id}>
      <Input
        id={id}
        type={totp ? "text" : "password"}
        inputMode={totp ? "numeric" : undefined}
        autoComplete={totp ? "one-time-code" : "current-password"}
        className="max-w-xs font-mono"
        value={value}
        onChange={(e) => onChange(e.target.value.trim())}
      />
    </Field>
  );
}

export function useConfirmBody() {
  const me = useMe();
  const totp = me.data?.user.totp_enabled ?? false;
  return (v: string) => (totp ? { totp_code: v } : { password: v });
}
