"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { api, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";

// Plugins (6/12): een functie die je aan- en uitzet. Staat een plugin uit,
// dan draait er niets van op de server en verdwijnen zijn pagina's uit het
// menu, de tabbladen en Ctrl K. De gegevens blijven bewaard.
export type Plugin = components["schemas"]["Plugin"];

const key = ["plugins"];

// One answer of the server holds the plugins and the groups of the list;
// every reader takes its part of it.
const listQuery = {
  queryKey: key,
  queryFn: async () => unwrap(await api.GET("/plugins")),
  staleTime: 60_000,
};

export function usePlugins(enabled = true) {
  return useQuery({ ...listQuery, select: (d) => d.plugins, enabled });
}

// usePluginGroups gives the groups of the list of plugins, in the order to
// show them.
export function usePluginGroups() {
  return useQuery({ ...listQuery, select: (d) => d.groups });
}

// useSetPlugin turns a plugin on or off. With cascade the plugins it
// requires go on with it, and the plugins that require it go off with it.
export function useSetPlugin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: { key: string; enabled: boolean; cascade?: boolean }) =>
      unwrap(await api.PUT("/plugins/{key}", { params: { path: { key: b.key } }, body: { enabled: b.enabled, cascade: b.cascade } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: key });
      void qc.invalidateQueries({ queryKey: ["nav-usage"] });
    },
  });
}

// useMarkPluginsSeen: the plugins that came with an update are not new any
// more, for everyone.
export function useMarkPluginsSeen() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/plugins/seen")),
    onSuccess: () => void qc.invalidateQueries({ queryKey: key }),
  });
}

// offPluginFor geeft de uitgezette plugin waar een adres bij hoort.
export function offPluginFor(plugins: Plugin[] | undefined, href: string): Plugin | undefined {
  if (!plugins) return undefined;
  const path = href.split(/[?#]/)[0];
  for (const p of plugins) {
    if (p.enabled) continue;
    for (const w of p.web ?? []) {
      if (path === w || path.startsWith(w + "/")) return p;
    }
  }
  return undefined;
}

export function pluginOffFor(plugins: Plugin[] | undefined, href: string): boolean {
  return !!offPluginFor(plugins, href);
}

// usePluginOff geeft een functie die zegt of een pagina bij een uitgezette
// plugin hoort. Zolang de lijst laadt, staat alles aan.
export function usePluginOff(): (href: string) => boolean {
  const plugins = usePlugins().data;
  return useCallback((href: string) => pluginOffFor(plugins, href), [plugins]);
}

// usePluginOn zegt of een plugin aan staat. Zolang de lijst laadt: nee, zodat
// een knop van een plugin die uit staat nooit even verschijnt.
export function usePluginOn(key: string): boolean {
  const plugins = usePlugins().data;
  return !!plugins?.find((p) => p.key === key)?.enabled;
}
