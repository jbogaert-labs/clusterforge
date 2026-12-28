"use client";

import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { FilterChips } from "@/components/docker/common";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useTOr, tr } from "@/lib/i18n";
import {
  alongWith,
  filterCounts,
  groupPlugins,
  matchesPlugin,
  passesFilter,
  pluginFilters,
  type PluginFilter,
} from "@/lib/pluginList";
import { useMarkPluginsSeen, usePluginGroups, usePlugins, useSetPlugin, type Plugin } from "@/lib/plugins";
import { fmtLocale } from "@/lib/tr";

// A plugin with its name and description in the language of the user.
type Row = Plugin & { experimental: boolean };

// A description longer than this starts folded to two lines.
const LONG = 150;

// andList writes "A, B and C" in the language of the user.
function andList(names: string[]): string {
  return new Intl.ListFormat(fmtLocale(), { style: "long", type: "conjunction" }).format(names);
}

// useRows gives the plugins with their name and description in the language
// of the user where there is a translation (keys plugin.<key>.name and
// plugin.<key>.description); otherwise the text of the server.
function useRows(): Row[] {
  const tOr = useTOr();
  return (usePlugins().data ?? []).map((p) => ({
    ...p,
    experimental: !!p.experimental,
    name: tOr(`plugin.${p.key}.name`, p.name),
    description: tOr(`plugin.${p.key}.description`, p.description),
  }));
}

// useToggle asks and then turns a plugin on or off. What the plugin needs
// goes on with it and what needs the plugin goes off with it: the question
// names those plugins, so nothing changes that the user did not see.
function useToggle(rows: Row[]) {
  const set = useSetPlugin();
  async function toggle(p: Row) {
    const on = !p.enabled;
    const others = alongWith(rows, p.key, on).map((o) => o.name);
    const vars = { name: p.name, others: andList(others) };
    let msg: string;
    if (others.length > 0) {
      msg = on ? tr("c.settings.pluginscard.aanzetten_met", vars) : tr("c.settings.pluginscard.uitzetten_met", vars);
    } else {
      msg = on
        ? tr("c.settings.pluginscard.aanzetten_de_achtergrondtaken_starten_en", vars)
        : tr("c.settings.pluginscard.uitzetten_de_achtergrondtaken_stoppen_en", vars);
    }
    // Turning off is not final: the question says so, in place of the
    // warning a question about stopping something gets by default.
    const undo = on ? undefined : tr("c.settings.pluginscard.uitzetten_terug");
    if (!(await askConfirm(msg, { confirmLabel: on ? tr("common.aanzetten") : tr("common.uitzetten"), undo }))) return;
    set.mutate(
      { key: p.key, enabled: on, cascade: others.length > 0 ? true : undefined },
      {
        onSuccess: () => {
          if (others.length > 0) {
            toast(on ? tr("c.settings.pluginscard.staat_aan_met", vars) : tr("c.settings.pluginscard.staat_uit_met", vars));
          } else {
            toast(on ? tr("c.settings.pluginscard.staat_aan", vars) : tr("c.settings.pluginscard.staat_uit", vars));
          }
        },
        onError: (e) => toast(e instanceof ApiError ? e.message : tr("c.settings.pluginscard.opslaan_mislukt"), "error"),
      },
    );
  }
  return { toggle, pending: set.isPending };
}

// PluginsCard (6/12): elke functie buiten de kern zet je hier aan of uit.
// Uit betekent: geen achtergrondtaken, geen API, geen pagina's in het menu.
// De gegevens blijven bewaard, zodat aanzetten verdergaat waar het was.
//
// The list has a search, filters and groups, and marks the plugins that came
// with an update: those are off until someone turns them on, so without a
// mark nobody knows they are there.
export function PluginsCard({ isAdmin }: { isAdmin: boolean }) {
  const q = usePlugins();
  const order = usePluginGroups().data ?? [];
  const rows = useRows();
  const { toggle, pending } = useToggle(rows);
  const seen = useMarkPluginsSeen();
  const tOr = useTOr();
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<PluginFilter>("all");
  // Groups the user closed, and descriptions the user unfolded.
  const [closed, setClosed] = useState<Record<string, boolean>>({});
  const [unfolded, setUnfolded] = useState<Record<string, boolean>>({});

  const names = new Map(rows.map((p) => [p.key, p.name]));
  const counts = filterCounts(rows);
  const fresh = rows.filter((p) => p.new);
  const shown = rows.filter((p) => passesFilter(p, filter) && matchesPlugin(p, query));
  const groups = groupPlugins(shown, order);
  // A search or a filter shows what it found, also in a group that was closed.
  const narrowed = query.trim() !== "" || filter !== "all";
  const filterLabel: Record<PluginFilter, string> = {
    all: tr("common.alles"),
    on: tr("common.aan"),
    off: tr("common.uit_2"),
    new: tr("common.nieuw"),
    experimental: tr("c.settings.pluginscard.experimental"),
  };
  const total = tr("c.settings.pluginscard.aantal_aan", { on: counts.on, total: counts.all });

  function markSeen() {
    seen.mutate(undefined, {
      onSuccess: () => setFilter((f) => (f === "new" ? "all" : f)),
      onError: (e) => toast(e instanceof ApiError ? e.message : tr("c.settings.pluginscard.opslaan_mislukt"), "error"),
    });
  }

  const freshNotice = fresh.length > 0 && (
    <Alert kind="info">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span>
          {fresh.length === 1
            ? tr("c.settings.pluginscard.nieuwe_plugin", { names: fresh[0].name })
            : tr("c.settings.pluginscard.nieuwe_plugins", { n: fresh.length, names: andList(fresh.map((p) => p.name)) })}
        </span>
        <span className="flex gap-2">
          {filter !== "new" && (
            <Button variant="secondary" onClick={() => setFilter("new")}>
              {tr("c.settings.pluginscard.toon_nieuwe")}
            </Button>
          )}
          {isAdmin && (
            <Button variant="secondary" disabled={seen.isPending} onClick={markSeen}>
              {tr("c.settings.pluginscard.gezien")}
            </Button>
          )}
        </span>
      </div>
    </Alert>
  );

  return (
    <Card
      title={
        <span className="flex flex-wrap items-baseline gap-x-3">
          {tr("c.settings.pluginscard.plugins")}
          {counts.all > 0 && <span className="text-sm font-normal text-slate-500 tabular-nums">{total}</span>}
        </span>
      }
      summary={
        <div className="space-y-3">
          <p className="text-sm text-slate-600 dark:text-slate-400">{tr("c.settings.pluginscard.functies_buiten_de_kern_van")}</p>
          {freshNotice}
          <ul aria-label={tr("c.settings.pluginscard.groepen")} className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
            {groupPlugins(rows, order).map((g) => (
              <li key={g.group}>
                {tOr(`plugins.group.${g.group}`, g.group)}{" "}
                <span className="text-xs text-slate-500 tabular-nums">
                  {g.on}/{g.plugins.length}
                </span>
              </li>
            ))}
          </ul>
        </div>
      }
    >
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.settings.pluginscard.functies_buiten_de_kern_van")}</p>
      {q.isError && <Alert>{tr("c.settings.pluginscard.kon_de_plugins_niet_laden")}</Alert>}
      {freshNotice && <div className="mb-3">{freshNotice}</div>}
      {counts.all > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-3">
          <Input
            type="search"
            className="max-w-xs"
            aria-label={tr("c.settings.pluginscard.zoek")}
            placeholder={tr("c.settings.pluginscard.zoek_op_naam_of_op")}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <FilterChips
            options={pluginFilters
              .filter((f) => f === "all" || f === filter || counts[f] > 0)
              .map((f) => ({ key: f, label: filterLabel[f], count: counts[f] }))}
            value={filter}
            onChange={setFilter}
          />
        </div>
      )}
      {counts.all > 0 && shown.length === 0 && (
        <p className="flex flex-wrap items-center gap-3 py-2 text-sm text-slate-600 dark:text-slate-400">
          {tr("c.settings.pluginscard.niets_gevonden")}
          <Button
            variant="secondary"
            onClick={() => {
              setQuery("");
              setFilter("all");
            }}
          >
            {tr("c.settings.pluginscard.alles_tonen")}
          </Button>
        </p>
      )}
      <div className="space-y-4">
        {groups.map((g) => {
          const open = narrowed || !closed[g.group];
          const label = tOr(`plugins.group.${g.group}`, g.group);
          return (
            <section key={g.group} aria-label={label}>
              <h3>
                <button
                  type="button"
                  aria-expanded={open}
                  disabled={narrowed}
                  onClick={() => setClosed((c) => ({ ...c, [g.group]: !c[g.group] }))}
                  className="flex w-full items-baseline gap-2 border-b border-slate-200 pb-1 text-left text-sm font-semibold dark:border-slate-800"
                >
                  <span aria-hidden className="w-3 text-slate-400">
                    {open ? "▾" : "▸"}
                  </span>
                  {label}
                  <span className="text-xs font-normal text-slate-500 tabular-nums">
                    {tr("c.settings.pluginscard.aantal_aan", { on: g.on, total: g.plugins.length })}
                  </span>
                </button>
              </h3>
              {open && (
                <ul className="divide-y divide-slate-200 dark:divide-slate-800">
                  {g.plugins.map((p) => {
                    const long = p.description.length > LONG;
                    const folded = long && !unfolded[p.key];
                    return (
                      <li key={p.key} className="flex items-start justify-between gap-3 py-2.5">
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-2 font-medium">
                            {p.web[0] && p.enabled ? (
                              <Link href={p.web[0]} className="hover:underline">
                                {p.name}
                              </Link>
                            ) : (
                              p.name
                            )}
                            {p.enabled ? <Badge tone="green">{tr("common.aan_2")}</Badge> : <Badge>{tr("common.uit")}</Badge>}
                            {p.new && (
                              <span title={addedHint(p)}>
                                <Badge tone="blue">{tr("common.nieuw")}</Badge>
                              </span>
                            )}
                            {p.experimental && (
                              <span title={tr("c.settings.pluginscard.experimental_hint")}>
                                <Badge tone="amber">{tr("c.settings.pluginscard.experimental")}</Badge>
                              </span>
                            )}
                          </div>
                          <p className={folded ? "line-clamp-2 text-sm text-slate-600 dark:text-slate-400" : "text-sm text-slate-600 dark:text-slate-400"}>
                            {p.description}
                          </p>
                          {long && (
                            <button
                              type="button"
                              aria-expanded={!folded}
                              onClick={() => setUnfolded((u) => ({ ...u, [p.key]: !u[p.key] }))}
                              className="text-xs text-brand-700 hover:underline dark:text-sky-300"
                            >
                              {folded ? tr("c.settings.pluginscard.meer") : tr("c.settings.pluginscard.minder")}
                            </button>
                          )}
                          {(p.requires.length > 0 || p.containers.length > 0) && (
                            <p className="text-xs text-slate-500">
                              {p.requires.length > 0 && <>{tr("c.settings.pluginscard.heeft_nodig")}{" "}{p.requires.map((k) => names.get(k) ?? k).join(", ")}. </>}
                              {p.containers.length > 0 && <>{tr("c.settings.pluginscard.eigen_container", { containers: p.containers.join(", ") })}</>}
                            </p>
                          )}
                        </div>
                        {isAdmin && (
                          <Button variant="secondary" className="shrink-0 whitespace-nowrap" disabled={pending} onClick={() => void toggle(p)}>
                            {p.enabled ? tr("common.uitzetten") : tr("common.aanzetten")}
                          </Button>
                        )}
                      </li>
                    );
                  })}
                </ul>
              )}
            </section>
          );
        })}
      </div>
    </Card>
  );
}

// addedHint says since when a new plugin is there, and with which version
// when the server knows one (a build without a version is called dev).
function addedHint(p: Plugin): string {
  const date = p.added_at ? new Date(p.added_at).toLocaleDateString(fmtLocale(), { day: "numeric", month: "long", year: "numeric" }) : "";
  if (!date) return tr("c.settings.pluginscard.nieuw_hint");
  if (p.added_in && p.added_in !== "dev") return tr("c.settings.pluginscard.nieuw_hint_versie", { version: p.added_in, date });
  return tr("c.settings.pluginscard.nieuw_hint_datum", { date });
}

// PluginOffNotice staat op een pagina van een plugin die uit staat. An
// administrator turns the plugin on right there.
export function PluginOffNotice({ plugin, isAdmin = false }: { plugin: Plugin; isAdmin?: boolean }) {
  const rows = useRows();
  const { toggle, pending } = useToggle(rows);
  const row = rows.find((p) => p.key === plugin.key);
  const name = row?.name ?? plugin.name;
  return (
    <Alert kind="info">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span>
          {tr("c.settings.pluginscard.de_plugin_staat_uit_zet", { name })}{" "}
          <Link href="/instellingen#plugins" className="underline">
            {tr("c.settings.pluginscard.instellingen_plugins")}</Link>
          .
        </span>
        {isAdmin && row && !row.enabled && (
          <Button variant="secondary" className="shrink-0 whitespace-nowrap" disabled={pending} onClick={() => void toggle(row)}>
            {tr("common.aanzetten")}
          </Button>
        )}
      </div>
    </Alert>
  );
}
