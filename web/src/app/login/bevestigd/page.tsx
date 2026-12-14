"use client";

import { useEffect, useState } from "react";
import { REAUTH_CHANNEL, type ReauthMessage } from "@/components/auth/ReauthDialog";
import { useT } from "@/lib/i18n";

// Hier komt het venster van "opnieuw bevestigen via Authentik" uit. Het
// meldt de uitkomst aan ClusterForge in het andere tabblad en sluit.
export default function ReauthDonePage() {
  const t = useT();
  const [msg, setMsg] = useState<ReauthMessage | null>(null);
  useEffect(() => {
    const q = new URLSearchParams(window.location.search);
    const m: ReauthMessage = { type: "cf-oidc-reauth", ok: q.get("ok") === "1", error: q.get("fout") ?? undefined };
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setMsg(m);
    try {
      new BroadcastChannel(REAUTH_CHANNEL).postMessage(m);
    } catch {
      /* oude browser: alleen opener */
    }
    window.opener?.postMessage(m, window.location.origin);
    if (m.ok) setTimeout(() => window.close(), 800);
  }, []);
  return (
    <main className="flex min-h-screen items-center justify-center px-4 text-center text-sm">
      <title>{`${t("reauth.title")} · ClusterForge`}</title>
      {!msg ? null : msg.ok ? (
        <p>{t("reauth.ok")}</p>
      ) : (
        <div className="max-w-sm space-y-2">
          <p className="font-medium text-red-700 dark:text-red-300">{t("reauth.failed")}</p>
          <p>{msg.error}</p>
          <button type="button" className="text-brand-600 underline" onClick={() => window.close()}>
            {t("reauth.close")}
          </button>
        </div>
      )}
    </main>
  );
}
