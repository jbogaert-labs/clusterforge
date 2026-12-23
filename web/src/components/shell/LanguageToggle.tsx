"use client";

import { languageNames, useLocale, useSetMyLocale, useT } from "@/lib/i18n";

// LanguageToggle switches the interface between the available languages
// from the top bar. It stores the user's own language (the same setting as
// Settings → Language), so it follows the user to other browsers; the page
// reloads in the new language once the choice is saved.
export function LanguageToggle() {
  const t = useT();
  const locale = useLocale();
  const set = useSetMyLocale();
  const langs = Object.keys(languageNames);
  const next = langs[(langs.indexOf(locale) + 1) % langs.length] ?? "en";
  const label = t("shell.language.switch", { lang: languageNames[next] ?? next });
  return (
    <button
      type="button"
      onClick={() => set.mutate(next)}
      disabled={set.isPending}
      title={label}
      aria-label={`${locale.toUpperCase()}: ${label}`}
      className="rounded-md px-1.5 py-1 text-xs font-semibold text-slate-600 uppercase hover:bg-slate-100 disabled:opacity-50 dark:text-slate-300 dark:hover:bg-slate-800"
    >
      {locale}
    </button>
  );
}
