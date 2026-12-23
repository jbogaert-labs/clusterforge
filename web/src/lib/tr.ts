// Vertalen zonder React (meertaligheid 13/12). Hier en niet in i18n.ts,
// omdat dit ook werkt in een module zonder "use client" (zoals
// not-found.tsx of gedeelde onderdelen). De taal zet useLocaleSync.

type Dictionary = Record<string, string>;

// Each language is a file of its own of about 1 MB. A page only loads the
// one it shows; both together were about half of what a visit downloads.
const loaders: Record<string, () => Promise<{ default: Dictionary }>> = {
  en: () => import("@/locales/en.json"),
  nl: () => import("@/locales/nl.json"),
};
export const isLocale = (l: string) => Object.hasOwn(loaders, l);

// The languages loaded so far.
export const dictionaries: Record<string, Dictionary> = {};
// Zoals in JSX: undefined, null en true/false tonen niets.
export type Vars = Record<string, string | number | boolean | null | undefined>;
export const storageKey = "cf-locale";

const show = (v: Vars[string]) => (v == null || typeof v === "boolean" ? "" : String(v));

export function translate(locale: string, key: string, vars?: Vars): string {
  const s = (dictionaries[locale] ?? dictionaries[initialLocale])?.[key] ?? key;
  if (!vars) return s;
  return s.replace(/\{(\w+)\}/g, (m, k: string) => (k in vars ? show(vars[k]) : m));
}

function storedLocale(): string | undefined {
  if (typeof window === "undefined") return undefined;
  try {
    return window.localStorage.getItem(storageKey) ?? undefined;
  } catch {
    return undefined;
  }
}

// De taal van deze sessie: bij het laden de laatst gebruikte taal van deze
// browser, daarna wat useLocaleSync vindt.
export const initialLocale = (() => {
  const s = storedLocale();
  return s && isLocale(s) ? s : "en";
})();

export async function loadDictionary(locale: string): Promise<void> {
  dictionaries[locale] ??= (await loaders[locale]()).default;
}

// Modules that translate while they load (tr() in a list at the top of a
// file) need the texts at once, so every importer waits for this one file.
await loadDictionary(initialLocale);

let currentLocale = initialLocale;

export function setCurrentLocale(l: string) {
  currentLocale = l;
}

// fmtLocale is de taal voor datums en getallen (Intl, toLocaleString): in
// het Nederlands zoals in België, in het Engels Brits (dag/maand, 24 uur).
// Wijzigt de taal, dan laadt de pagina opnieuw, dus ook formatters die
// bovenaan een bestand gemaakt worden kloppen.
export function fmtLocale(): string {
  return currentLocale === "nl" ? "nl-BE" : "en-GB";
}

// currentLang is de taal van deze sessie; de API-client stuurt ze mee
// (X-CF-Locale), zodat de server zijn teksten in die taal teruggeeft.
export function currentLang(): string {
  return currentLocale;
}

// tr vertaalt buiten een hook (ook in lijsten bovenaan een bestand en in
// hulpfuncties). Wijzigt de taal, dan laadt de pagina één keer opnieuw
// (useLocaleSync), zodat ook teksten die bij het laden berekend zijn kloppen.
export function tr(key: string, vars?: Vars): string {
  return translate(currentLocale, key, vars);
}

// fmtDec is een getal met vaste decimalen in de taal van de interface
// (komma in het Nederlands, punt in het Engels), zonder duizendtallen.
export function fmtDec(v: number, digits: number): string {
  return v.toLocaleString(fmtLocale(), { minimumFractionDigits: digits, maximumFractionDigits: digits, useGrouping: false });
}

// hours gives a duration in hours with the unit of the language ("3 u" in
// Dutch, "3 h" in English).
export function hours(n: number | string): string {
  return tr("unit.hours", { n });
}
