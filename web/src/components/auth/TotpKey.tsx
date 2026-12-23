"use client";

import { useState } from "react";
import { tr } from "@/lib/tr";

// TotpKey: the key of a new two-factor setup, to type in by hand, with a
// copy button and a link that opens the authenticator app on this device
// (handy on a phone, where scanning your own screen is not possible).
export function TotpKey({ secret, url }: { secret: string; url: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="space-y-2 text-sm">
      <p className="text-xs text-slate-500 dark:text-slate-400">{tr("c.auth.totpkey.of_handmatig")}</p>
      <div className="flex items-start gap-2 rounded bg-slate-100 px-2 py-1 dark:bg-slate-800">
        <code className="min-w-0 flex-1 break-all font-mono text-xs leading-6">{secret}</code>
        <button
          type="button"
          className="shrink-0 rounded px-2 py-0.5 text-xs text-slate-600 hover:bg-slate-200 dark:text-slate-300 dark:hover:bg-slate-700"
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(secret);
              setCopied(true);
              setTimeout(() => setCopied(false), 1500);
            } catch {
              // No clipboard (http without TLS): selecting and copying still works.
            }
          }}
        >
          {copied ? tr("c.auth.accountrecovery.gekopieerd") : tr("c.auth.accountrecovery.kopieer")}
        </button>
      </div>
      <a href={url} className="inline-block text-xs font-medium text-brand-700 underline dark:text-brand-300">
        {tr("c.auth.totpkey.open_in_app")}
      </a>
    </div>
  );
}
