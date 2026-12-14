"use client";

import { Alert, Card, Field, Select } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { languageNames, usePublicLocale, useSetDefaultLocale, useSetMyLocale, useT, tr } from "@/lib/i18n";

// Taal (meertaligheid, Jonas 13/12): je eigen taal en, voor beheerders, de
// standaardtaal van de installatie.
export function LanguageCard({ isAdmin }: { isAdmin: boolean }) {
  const t = useT();
  const me = useMe().data;
  const pub = usePublicLocale().data;
  const mine = useSetMyLocale();
  const def = useSetDefaultLocale();
  const available = pub?.available ?? Object.keys(languageNames);
  const defaultLocale = me?.default_locale ?? pub?.default_locale ?? tr("common.en_2");
  return (
    <Card title={t("lang.title")}>
      <div className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-400">{t("lang.intro")}</p>
        <Field label={t("lang.mine")} htmlFor="lang-mine">
          <Select id="lang-mine" value={me?.locale ?? ""} disabled={mine.isPending} onChange={(e) => mine.mutate(e.target.value || null)}>
            <option value="">{t("lang.useDefault", { lang: languageNames[defaultLocale] ?? defaultLocale })}</option>
            {available.map((l) => (
              <option key={l} value={l}>
                {languageNames[l] ?? l}
              </option>
            ))}
          </Select>
        </Field>
        {isAdmin && (
          <Field label={t("lang.default")} htmlFor="lang-default" hint={t("lang.defaultHint")}>
            <Select id="lang-default" value={defaultLocale} disabled={def.isPending} onChange={(e) => def.mutate(e.target.value)}>
              {available.map((l) => (
                <option key={l} value={l}>
                  {languageNames[l] ?? l}
                </option>
              ))}
            </Select>
          </Field>
        )}
        {(mine.isSuccess || def.isSuccess) && <p className="text-green-700 dark:text-green-300">{t("lang.saved")}</p>}
        {mine.isError && <Alert>{mine.error.message}</Alert>}
        {def.isError && <Alert>{def.error.message}</Alert>}
      </div>
    </Card>
  );
}
