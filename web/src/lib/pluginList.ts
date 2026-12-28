// The list under Settings → Plugins: which plugins a search and a filter
// leave, in which groups they stand, and which plugins go on or off together.
// No React and no imports, so `pnpm test` runs this file as it is.

export type ListedPlugin = {
  key: string;
  // Name and description in the language of the user.
  name: string;
  description: string;
  group: string;
  enabled: boolean;
  new: boolean;
  experimental?: boolean;
  requires: string[];
};

export type PluginFilter = "all" | "on" | "off" | "new" | "experimental";

export const pluginFilters: PluginFilter[] = ["all", "on", "off", "new", "experimental"];

// fold makes a text comparable: lower case and without accents, so
// "veiligheidskopie voor" finds "Veiligheidskopie vóór updates".
export function fold(s: string): string {
  return s
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase();
}

// matchesPlugin: every word of the search is in the name, the key or the
// description. An empty search matches everything.
export function matchesPlugin(p: ListedPlugin, query: string): boolean {
  const words = fold(query).split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const hay = fold(`${p.name} ${p.key} ${p.description}`);
  return words.every((w) => hay.includes(w));
}

export function passesFilter(p: ListedPlugin, filter: PluginFilter): boolean {
  switch (filter) {
    case "on":
      return p.enabled;
    case "off":
      return !p.enabled;
    case "new":
      return p.new;
    case "experimental":
      return !!p.experimental;
    default:
      return true;
  }
}

// filterCounts: how many plugins each filter leaves.
export function filterCounts(plugins: ListedPlugin[]): Record<PluginFilter, number> {
  const out: Record<PluginFilter, number> = { all: 0, on: 0, off: 0, new: 0, experimental: 0 };
  for (const p of plugins) for (const f of pluginFilters) if (passesFilter(p, f)) out[f]++;
  return out;
}

export type PluginGroup<T> = { group: string; plugins: T[]; on: number };

// groupPlugins puts the plugins in their groups, in the order the server
// gives the groups. A group the server did not name comes last, an empty
// group is left out, and inside a group the plugins keep their order: a
// plugin stands below the one it builds on.
export function groupPlugins<T extends ListedPlugin>(plugins: T[], order: string[]): PluginGroup<T>[] {
  const byGroup = new Map<string, T[]>();
  for (const g of order) byGroup.set(g, []);
  for (const p of plugins) {
    const list = byGroup.get(p.group);
    if (list) list.push(p);
    else byGroup.set(p.group, [p]);
  }
  const out: PluginGroup<T>[] = [];
  for (const [group, list] of byGroup) {
    if (list.length > 0) out.push({ group, plugins: list, on: list.filter((p) => p.enabled).length });
  }
  return out;
}

// alongWith gives the other plugins that change when the plugin with key goes
// on (what it requires and is off, the deepest first) or off (what requires
// it and is on, the furthest first). The server decides in the end; this is
// what the question to the user names.
export function alongWith<T extends ListedPlugin>(plugins: T[], key: string, on: boolean): T[] {
  const byKey = new Map(plugins.map((p) => [p.key, p]));
  const out: T[] = [];
  const done = new Set<string>();
  const walk = (p: T) => {
    if (done.has(p.key)) return;
    done.add(p.key);
    if (on) {
      for (const r of p.requires) {
        const rp = byKey.get(r);
        if (rp) walk(rp);
      }
    } else {
      for (const d of plugins) if (d.requires.includes(p.key)) walk(d);
    }
    if (p.key !== key && p.enabled !== on) out.push(p);
  };
  const start = byKey.get(key);
  if (start) walk(start);
  return out;
}
