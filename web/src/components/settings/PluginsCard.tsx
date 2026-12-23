"use client";

import Link from "next/link";
import { askConfirm } from "@/components/Confirm";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useTOr, tr } from "@/lib/i18n";
import { usePlugins, useSetPlugin, type Plugin } from "@/lib/plugins";

// PluginsCard (6/12): elke functie buiten de kern zet je hier aan of uit.
// Uit betekent: geen achtergrondtaken, geen API, geen pagina's in het menu.
// De gegevens blijven bewaard, zodat aanzetten verdergaat waar het was.
export function PluginsCard({ isAdmin }: { isAdmin: boolean }) {
  const q = usePlugins();
  const set = useSetPlugin();
  // Naam en uitleg in de taal van de gebruiker waar er een vertaling is
  // (sleutels plugin.<key>.name/description); anders de tekst van de server.
  const tOr = useTOr();
  const names = new Map((q.data ?? []).map((p) => [p.key, tOr(`plugin.${p.key}.name`, p.name)]));

  async function toggle(p: Plugin) {
    const on = !p.enabled;
    const name = names.get(p.key) ?? p.name;
    const msg = on
      ? tr("c.settings.pluginscard.aanzetten_de_achtergrondtaken_starten_en", { name })
      : tr("c.settings.pluginscard.uitzetten_de_achtergrondtaken_stoppen_en", { name });
    if (!(await askConfirm(msg, { confirmLabel: on ? tr("common.aanzetten") : tr("common.uitzetten") }))) return;
    set.mutate(
      { key: p.key, enabled: on },
      {
        onSuccess: () => toast(on ? tr("c.settings.pluginscard.staat_aan", { name }) : tr("c.settings.pluginscard.staat_uit", { name })),
        onError: (e) => toast(e instanceof ApiError ? e.message : tr("c.settings.pluginscard.opslaan_mislukt"), "error"),
      },
    );
  }

  return (
    <Card title={tr("c.settings.pluginscard.plugins")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.settings.pluginscard.functies_buiten_de_kern_van")}</p>
      {q.isError && <Alert>{tr("c.settings.pluginscard.kon_de_plugins_niet_laden")}</Alert>}
      <ul className="divide-y divide-slate-200 dark:divide-slate-800">
        {(q.data ?? []).map((p) => (
          <li key={p.key} className="flex items-start justify-between gap-3 py-2.5">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2 font-medium">
                {p.web[0] && p.enabled ? (
                  <Link href={p.web[0]} className="hover:underline">
                    {tOr(`plugin.${p.key}.name`, p.name)}
                  </Link>
                ) : (
                  tOr(`plugin.${p.key}.name`, p.name)
                )}
                {p.enabled ? <Badge tone="green">{tr("common.aan_2")}</Badge> : <Badge>{tr("common.uit")}</Badge>}
                {p.experimental && (
                  <span title={tr("c.settings.pluginscard.experimental_hint")}>
                    <Badge tone="amber">{tr("c.settings.pluginscard.experimental")}</Badge>
                  </span>
                )}
              </div>
              <p className="text-sm text-slate-600 dark:text-slate-400">{tOr(`plugin.${p.key}.description`, p.description)}</p>
              {(p.requires.length > 0 || p.containers.length > 0) && (
                <p className="text-xs text-slate-500">
                  {p.requires.length > 0 && <>{tr("c.settings.pluginscard.heeft_nodig")}{" "}{p.requires.map((k) => names.get(k) ?? k).join(", ")}. </>}
                  {p.containers.length > 0 && <>{tr("c.settings.pluginscard.eigen_container", { containers: p.containers.join(", ") })}</>}
                </p>
              )}
            </div>
            {isAdmin && (
              <Button variant="secondary" disabled={set.isPending} onClick={() => void toggle(p)}>
                {p.enabled ? tr("common.uitzetten") : tr("common.aanzetten")}
              </Button>
            )}
          </li>
        ))}
      </ul>
    </Card>
  );
}

// PluginOffNotice staat op een pagina van een plugin die uit staat.
export function PluginOffNotice({ plugin }: { plugin: Plugin }) {
  const tOr = useTOr();
  const name = tOr(`plugin.${plugin.key}.name`, plugin.name);
  return (
    <Alert kind="info">
      {tr("c.settings.pluginscard.de_plugin_staat_uit_zet", { name })}{" "}
      <Link href="/instellingen#plugins" className="underline">
        {tr("c.settings.pluginscard.instellingen_plugins")}</Link>
      .
    </Alert>
  );
}
