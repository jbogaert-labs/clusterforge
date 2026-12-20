"use client";

import Link from "next/link";
import { useSyncExternalStore } from "react";
import { GroupIcon } from "@/components/shell/icons";
import { cx } from "@/components/ui";
import { NavBadge } from "@/components/shell/NavBadge";
import { useNavModel, type BadgeMap } from "@/components/shell/navModel";
import type { NavItem } from "@/lib/nav";
import { useT } from "@/lib/i18n";

// Welke hoofditems je zelf openklapte; de groep van de pagina waar je bent
// staat altijd open, de rest is standaard dicht (fase 47).
const openKey = "cf-nav-open";

const listeners = new Set<() => void>();
let cache: { raw: string | null; value: string[] } = { raw: null, value: [] };
const none: string[] = [];

function readOpen(): string[] {
  let raw: string | null = null;
  try {
    raw = localStorage.getItem(openKey);
  } catch {
    return none;
  }
  if (raw === cache.raw) return cache.value;
  let value: string[] = [];
  try {
    const v = JSON.parse(raw ?? "[]");
    if (Array.isArray(v)) value = v.filter((x) => typeof x === "string");
  } catch {
    // kapotte waarde: alles dicht
  }
  cache = { raw, value };
  return value;
}

function writeOpen(next: string[]) {
  try {
    localStorage.setItem(openKey, JSON.stringify(next));
  } catch {
    // niet bewaard
  }
  for (const l of listeners) l();
}

// Sidebar is het menu in de lade op een smal scherm; op een groot scherm
// staat hetzelfde menu in de bovenbalk (TopNav). Zes hoofditems (fase 47).
// Een hoofditem opent zijn eerste pagina en klapt zijn onderdelen open; de pijl klapt alleen open of
// dicht. Onderdelen die niet in gebruik zijn (Kubernetes, GitOps, …) staan
// er pas als ze iets beheren, of met "Alles tonen". badges zijn tellers,
// zoals open incidenten.
export function Sidebar({
  pathname,
  isAdmin,
  badges,
  onNavigate,
}: {
  pathname: string;
  isAdmin: boolean;
  badges?: BadgeMap;
  onNavigate?: () => void;
}) {
  const t = useT();
  const { active, activeGroup, groups, hidden, showAll, setShowAll, badgeOf } = useNavModel(pathname, isAdmin, badges);
  const opened = useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    readOpen,
    () => none,
  );

  function toggle(id: string) {
    writeOpen(opened.includes(id) ? opened.filter((x) => x !== id) : [...opened, id]);
  }

  const item = (i: NavItem) => {
    const on = active === i.href;
    return (
      <Link
        key={i.href}
        href={i.href}
        onClick={onNavigate}
        aria-current={on ? "page" : undefined}
        className={cx(
          "flex items-center justify-between gap-2 rounded-md py-1.5 pr-3 pl-9 text-sm",
          on
            ? "bg-brand-50 font-medium text-brand-700 dark:bg-slate-800 dark:text-white"
            : "text-slate-600 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-800",
        )}
      >
        <span className="truncate">{i.label}</span>
        <NavBadge badge={badgeOf(i)} />
      </Link>
    );
  };

  return (
    <nav aria-label={t("shell.mainMenu")} className="space-y-0.5 px-3 pb-4">
      {groups.map(({ group: g, items, badge: groupBadge }) => {
        if (items.length === 0) return null;
        const here = g.id === activeGroup;
        const open = here || opened.includes(g.id);
        return (
          <div key={g.id}>
            <div
              className={cx(
                "flex items-center rounded-md",
                here ? "text-brand-700 dark:text-white" : "text-slate-800 hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-800",
              )}
            >
              <Link
                href={items[0].href}
                onClick={() => {
                  if (!opened.includes(g.id)) writeOpen([...opened, g.id]);
                  onNavigate?.();
                }}
                className="flex min-w-0 flex-1 items-center gap-2.5 px-3 py-2 text-sm font-semibold"
              >
                <GroupIcon id={g.id} />
                <span className="min-w-0 leading-tight">{g.label}</span>
                {!open && <span className="ml-auto shrink-0"><NavBadge badge={groupBadge} /></span>}
              </Link>
              <button
                type="button"
                onClick={() => toggle(g.id)}
                aria-expanded={open}
                aria-label={open ? t("c.shell.sidebar.collapse", { name: g.label }) : t("c.shell.sidebar.expand", { name: g.label })}
                disabled={here}
                className="rounded px-2 py-2 text-slate-500 dark:text-slate-400 hover:text-slate-700 disabled:opacity-40 dark:hover:text-slate-200"
              >
                <span aria-hidden className={cx("inline-block transition-transform", open ? "rotate-90" : "")}>
                  ›
                </span>
              </button>
            </div>
            {open && <div className="mt-0.5 mb-1.5 space-y-0.5">{items.map(item)}</div>}
          </div>
        );
      })}
      {(hidden > 0 || showAll) && (
        <button
          type="button"
          onClick={() => setShowAll(!showAll)}
          className="mt-3 w-full rounded px-3 py-1 text-left text-xs text-slate-500 hover:text-slate-800 dark:hover:text-slate-200"
        >
          {showAll ? t("shell.showUsed") : t("shell.showAll", { count: hidden })}
        </button>
      )}
    </nav>
  );
}
