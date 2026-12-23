"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useState } from "react";
import { api, unwrap } from "@/lib/api/client";
import { meQueryKey, useMe } from "@/lib/auth";
import { localizeNav } from "@/lib/nav";
import { dictionaries, initialLocale, isLocale, loadDictionary, setCurrentLocale, storageKey, translate, type Vars } from "@/lib/tr";

export { tr, translate, type Vars } from "@/lib/tr";

// Meertaligheid. Elke tekst staat in een vertaalbestand
// (src/locales/<taal>.json, platte sleutels); de code gebruikt alleen
// sleutels: t("about.title"). Een taal erbij = een bestand erbij, hier in
// dictionaries en in internal/locale (Available) op de server.
// Zonder vertaling valt een sleutel terug op Engels, dan op de sleutel.
//
// Welke taal: je eigen keuze (Instellingen → Taal), anders de standaardtaal
// van de installatie, anders Engels. Op de loginpagina de standaardtaal.
//
// Buiten een component (lijsten, hulpfuncties) gebruik je tr(sleutel).

export const languageNames: Record<string, string> = { en: "English", nl: "Nederlands" };
const localeKey = ["locale"] as const;

export function usePublicLocale(enabled = true) {
  return useQuery({
    queryKey: localeKey,
    queryFn: async () => unwrap(await api.GET("/locale")),
    staleTime: 5 * 60_000,
    enabled,
  });
}

function stored(): string | undefined {
  if (typeof window === "undefined") return undefined;
  try {
    return window.localStorage.getItem(storageKey) ?? undefined;
  } catch {
    return undefined;
  }
}

// useLocale geeft de taal van deze gebruiker.
export function useLocale(): string {
  const me = useMe().data;
  const pub = usePublicLocale(me === null).data;
  const l = me ? (me.locale ?? me.default_locale) : pub?.default_locale;
  const chosen = l ?? stored() ?? "en";
  return isLocale(chosen) ? chosen : "en";
}

// useT geeft t(sleutel, variabelen) in de taal van deze gebruiker.
export function useT(): (key: string, vars?: Vars) => string {
  const locale = useLocale();
  return useCallback((key: string, vars?: Vars) => translate(locale, key, vars), [locale]);
}

// useTOr vertaalt een sleutel die niet altijd bestaat, zoals
// "plugin.<key>.description": zonder vertaling in deze taal blijft de tekst
// die de server gaf (geen terugval op Engels: dat zou een Nederlandse
// tekst van de server door Engels vervangen voor nl).
export function useTOr(): (key: string, fallback: string) => string {
  const locale = useLocale();
  return useCallback((key: string, fallback: string) => dictionaries[locale]?.[key] ?? fallback, [locale]);
}

// useLocaleSync zet <html lang>, onthoudt de taal voor de volgende keer en
// vertaalt het menu (de lijst in nav.ts).
export function useLocaleSync(): string {
  const locale = useLocale();
  setCurrentLocale(locale);
  localizeNav((k) => dictionaries[locale]?.[k]);
  const [, setLoaded] = useState("");
  useEffect(() => {
    document.documentElement.lang = locale;
    let saved = false;
    try {
      window.localStorage.setItem(storageKey, locale);
      saved = window.localStorage.getItem(storageKey) === locale;
    } catch {
      // privévenster: niet onthouden
    }
    // Teksten die al bij het laden berekend zijn, staan nog in de oude
    // taal: één keer herladen (alleen als de keuze bewaard is, anders zou
    // het blijven herladen).
    if (locale === initialLocale) return;
    if (saved) window.location.reload();
    else void loadDictionary(locale).then(() => setLoaded(locale));
  }, [locale]);
  return locale;
}

export function useSetMyLocale() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (locale: string | null) => {
      unwrap(await api.PUT("/auth/me/locale", { body: { locale } }));
    },
    onSuccess: () => void qc.invalidateQueries({ queryKey: meQueryKey }),
  });
}

export function useSetDefaultLocale() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (default_locale: string) => unwrap(await api.PUT("/locale", { body: { default_locale } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: localeKey });
      void qc.invalidateQueries({ queryKey: meQueryKey });
    },
  });
}
