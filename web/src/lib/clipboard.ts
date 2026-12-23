"use client";

import { toast } from "@/components/Toast";
import { tr } from "@/lib/tr";

// copyText zet tekst op het klembord. navigator.clipboard bestaat alleen
// over https (of localhost); ClusterForge draait vaak over http in het LAN.
// Dan valt het terug op een verborgen tekstvak met execCommand("copy").
// Geeft true als het lukte; anders meldt een toast dat je zelf moet kopiëren.
export async function copyText(text: string, done = tr("common.gekopieerd")): Promise<boolean> {
  let ok = false;
  try {
    if (window.isSecureContext && navigator.clipboard) {
      await navigator.clipboard.writeText(text);
      ok = true;
    }
  } catch {
    ok = false;
  }
  if (!ok) {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.top = "-1000px";
    const before = document.activeElement as HTMLElement | null;
    document.body.appendChild(ta);
    ta.select();
    try {
      ok = document.execCommand("copy");
    } catch {
      ok = false;
    }
    document.body.removeChild(ta);
    before?.focus();
  }
  toast(ok ? done : tr("l.clipboard.kopieren_lukte_niet_selecteer_de"), ok ? "success" : "error");
  return ok;
}
