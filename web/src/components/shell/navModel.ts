"use client";

import { activeHref, groupOf, platformOf, inUse, itemHrefs, navGroups, navPlatforms, type NavGroup, type NavItem, type NavPlatform } from "@/lib/nav";
import { useNavUsage, useShowAll } from "@/lib/navUsage";
import { usePluginOff } from "@/lib/plugins";

export type Badge = { count: number; tone: "red" | "amber" };
export type BadgeMap = Record<string, Badge>;

// sumBadges telt tellers op; rood wint van oranje.
export function sumBadges(list: (Badge | undefined)[]): Badge | undefined {
  let out: Badge | undefined;
  for (const b of list) {
    if (!b || b.count <= 0) continue;
    out = { count: (out?.count ?? 0) + b.count, tone: out?.tone === "red" || b.tone === "red" ? "red" : "amber" };
  }
  return out;
}

export type NavModelGroup = {
  group: NavGroup;
  items: NavItem[];
  // hidden is hoeveel items van deze groep niet in gebruik zijn en dus
  // alleen met "Alles tonen" in het menu staan.
  hidden: number;
  badge?: Badge;
};

export type NavModel = {
  active: string | null;
  // activePlatform is het platform van deze pagina, als er een is.
  activePlatform: string | null;
  activeGroup: string | null;
  groups: NavModelGroup[];
  // platforms zijn de platformen in gebruik (of alle met "Alles tonen"),
  // voor het menu Infrastructuur.
  platforms: { platform: NavPlatform; badge?: Badge }[];
  hidden: number;
  showAll: boolean;
  setShowAll: (on: boolean) => void;
  badgeOf: (i: NavItem) => Badge | undefined;
};

export const platformsHref = "/platformen";

// useNavModel is wat het menu toont, voor de bovenbalk en de lade op mobiel:
// dezelfde regels voor beheerders, plugins die uit staan, onderdelen die
// niet in gebruik zijn (fase 47) en tellers.
export function useNavModel(pathname: string, isAdmin: boolean, badges?: BadgeMap): NavModel {
  const active = activeHref(pathname);
  const activeGroup = groupOf(active);
  const usage = useNavUsage().data;
  const pluginOff = usePluginOff();
  const [showAll, setShowAll] = useShowAll();

  const badgeOf = (i: NavItem) => sumBadges(itemHrefs(i).map((h) => badges?.[h]));
  const platformUsed = (p: NavPlatform) => inUse(p, usage) && !pluginOff(p.items[0].href);
  const platformsUsed = navPlatforms.some(platformUsed);

  const groups = navGroups.map((g): NavModelGroup => {
    let groupHidden = 0;
    const items = g.items.filter((i) => {
      if (i.adminOnly && !isAdmin) return false;
      // Een uitgezette plugin staat nooit in het menu, ook niet met "Alles tonen".
      if (pluginOff(i.href)) return false;
      const used = i.href === platformsHref ? platformsUsed : inUse(i, usage);
      // Wat je nu open hebt, staat er altijd.
      if (!used && !showAll && active !== i.href) {
        groupHidden++;
        return false;
      }
      return true;
    });
    return { group: g, items, hidden: groupHidden, badge: sumBadges(g.items.map(badgeOf)) };
  });

  const hidden = groups.reduce((n, g) => n + g.hidden, 0);

  const platforms = navPlatforms
    .filter((p) => !pluginOff(p.items[0].href) && (showAll || platformUsed(p)))
    .map((p) => ({ platform: p, badge: sumBadges(p.items.map(badgeOf)) }));

  return { active, activePlatform: platformOf(pathname)?.platform.id ?? null, activeGroup, groups, platforms, hidden, showAll, setShowAll, badgeOf };
}
