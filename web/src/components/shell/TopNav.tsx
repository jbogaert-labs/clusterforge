"use client";

import Link from "next/link";
import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { NavBadge } from "@/components/shell/NavBadge";
import { platformsHref, useNavModel, type Badge, type BadgeMap, type NavModelGroup } from "@/components/shell/navModel";
import { GroupIcon } from "@/components/shell/icons";
import { cx } from "@/components/ui";
import { useT } from "@/lib/i18n";
import type { NavItem } from "@/lib/nav";

// De groep met de instellingen staat niet als tekst in de balk maar achter
// het tandwiel rechts, zoals in de andere jbogaert-labs-apps.
export const adminGroup = "admin";

// TopNav is het menu in de bovenbalk op een groot scherm: elk hoofditem
// klapt een lijst uit met zijn onderdelen, zoals in media. Het menu volgt
// dezelfde regels als de lade op mobiel (useNavModel). Infrastructuur toont
// ernaast de platformen die in gebruik zijn.
export function TopNav({ pathname, isAdmin, badges }: { pathname: string; isAdmin: boolean; badges?: BadgeMap }) {
  const t = useT();
  const model = useNavModel(pathname, isAdmin, badges);
  const [open, setOpen] = useOpenMenu(pathname);

  return (
    <nav aria-label={t("shell.mainMenu")} className="flex min-w-0 items-center gap-0.5">
      {model.groups
        .filter((g) => g.group.id !== adminGroup && g.items.length > 0)
        .map((g) => (
          <NavMenu
            key={g.group.id}
            id={g.group.id}
            label={g.group.label}
            badge={g.badge}
            here={model.activeGroup === g.group.id}
            open={open === g.group.id}
            setOpen={(o: boolean) => setOpen(o ? g.group.id : null)}
          >
            {(close) => <GroupPanel g={g} model={model} close={close} />}
          </NavMenu>
        ))}
    </nav>
  );
}

// AdminMenu is het tandwiel rechts in de bovenbalk met de groep Instellingen.
export function AdminMenu({ pathname, isAdmin, badges }: { pathname: string; isAdmin: boolean; badges?: BadgeMap }) {
  const model = useNavModel(pathname, isAdmin, badges);
  const [openId, setOpenId] = useOpenMenu(pathname);
  const open = openId === adminGroup;
  const setOpen = (o: boolean) => setOpenId(o ? adminGroup : null);
  const g = model.groups.find((x) => x.group.id === adminGroup);
  if (!g || g.items.length === 0) return null;
  return (
    <NavMenu
      id={adminGroup}
      label={g.group.label}
      icon
      align="right"
      badge={g.badge}
      here={model.activeGroup === adminGroup}
      open={open}
      setOpen={setOpen}
    >
      {(close) => (
        <>
          <ColumnTitle>{g.group.label}</ColumnTitle>
          <GroupPanel g={g} model={model} close={close} />
        </>
      )}
    </NavMenu>
  );
}

// useOpenMenu is welke uitklaplijst open is. Ze hoort bij de pagina waar ze
// openging: na een navigatie is ze vanzelf dicht.
function useOpenMenu(pathname: string): [string | null, (id: string | null) => void] {
  const [state, setState] = useState<{ id: string; at: string } | null>(null);
  const open = state && state.at === pathname ? state.id : null;
  return [open, (id) => setState(id ? { id, at: pathname } : null)];
}

// NavMenu is een knop met een uitklaplijst. Dicht bij een klik ernaast,
// Escape, of als je naar een andere pagina gaat. Met ↓ ga je de lijst in,
// ↑ ↓ Home End lopen door de lijst.
function NavMenu({
  id,
  label,
  icon,
  align = "left",
  badge,
  here,
  open,
  setOpen,
  children,
}: {
  id: string;
  label: string;
  icon?: boolean;
  align?: "left" | "right";
  badge?: Badge;
  here: boolean;
  open: boolean;
  setOpen: (open: boolean) => void;
  children: (close: () => void) => ReactNode;
}) {
  const panelId = useId();
  const root = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (root.current && !root.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [open, setOpen]);

  const links = () => Array.from(panel.current?.querySelectorAll<HTMLElement>("a,button") ?? []);
  const focusAt = (i: number) => {
    const l = links();
    if (l.length) l[(i + l.length) % l.length].focus();
  };

  const onButtonKey = (e: KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      if (!open) setOpen(true);
      // Na het tekenen van de lijst.
      requestAnimationFrame(() => focusAt(0));
    } else if (e.key === "Escape" && open) {
      setOpen(false);
    }
  };

  const onPanelKey = (e: KeyboardEvent) => {
    const l = links();
    const i = l.indexOf(document.activeElement as HTMLElement);
    if (e.key === "Escape") {
      e.preventDefault();
      setOpen(false);
      button.current?.focus();
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      focusAt(i + 1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      focusAt(i - 1);
    } else if (e.key === "Home") {
      e.preventDefault();
      focusAt(0);
    } else if (e.key === "End") {
      e.preventDefault();
      focusAt(-1);
    }
  };

  return (
    <div ref={root} className="relative" data-nav-menu={id}>
      <button
        ref={button}
        type="button"
        aria-expanded={open}
        aria-controls={open ? panelId : undefined}
        aria-label={icon ? label : undefined}
        title={icon ? label : undefined}
        onClick={() => setOpen(!open)}
        onKeyDown={onButtonKey}
        className={cx(
          "flex items-center gap-1.5 rounded-md text-sm whitespace-nowrap",
          icon ? "p-1.5" : "px-2.5 py-1.5 font-medium",
          here || open
            ? "bg-brand-50 text-brand-700 dark:bg-slate-800 dark:text-white"
            : "text-slate-700 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800",
        )}
      >
        {icon ? <GroupIcon id={id} /> : label}
        <NavBadge badge={badge} />
        {!icon && (
          <span aria-hidden className={cx("text-[10px] text-slate-500 dark:text-slate-400 transition-transform", open && "rotate-180")}>
            ▾
          </span>
        )}
      </button>
      {open && (
        <div
          ref={panel}
          id={panelId}
          onKeyDown={onPanelKey}
          className={cx(
            "absolute top-full z-40 mt-1.5 rounded-lg border border-slate-200 bg-white p-1.5 shadow-lg dark:border-slate-700 dark:bg-slate-900",
            align === "right" ? "right-0" : "left-0",
          )}
        >
          {children(() => setOpen(false))}
        </div>
      )}
    </div>
  );
}

function MenuLink({ item, label, on, badge, close }: { item: NavItem | { href: string }; label: string; on: boolean; badge?: Badge; close: () => void }) {
  return (
    <Link
      href={item.href}
      onClick={close}
      aria-current={on ? "page" : undefined}
      className={cx(
        "flex items-center justify-between gap-6 rounded-md px-3 py-1.5 text-sm whitespace-nowrap focus:outline-none focus-visible:ring-2 focus-visible:ring-brand-500",
        on
          ? "bg-brand-50 font-medium text-brand-700 dark:bg-slate-800 dark:text-white"
          : "text-slate-700 hover:bg-slate-100 focus:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800 dark:focus:bg-slate-800",
      )}
    >
      <span>{label}</span>
      <NavBadge badge={badge} />
    </Link>
  );
}

function ColumnTitle({ children }: { children: ReactNode }) {
  return <div className="px-3 pt-1.5 pb-1 text-[11px] font-semibold tracking-wide text-slate-500 dark:text-slate-400 uppercase">{children}</div>;
}

// GroupPanel is de inhoud van een uitklaplijst. Bij Infrastructuur staan de
// platformen in een tweede kolom in plaats van achter één item Platformen.
function GroupPanel({ g, model, close }: { g: NavModelGroup; model: ReturnType<typeof useNavModel>; close: () => void }) {
  const t = useT();
  const withPlatforms = g.items.some((i) => i.href === platformsHref);
  const items = withPlatforms ? g.items.filter((i) => i.href !== platformsHref) : g.items;
  const list = (
    <div className="min-w-52">
      {withPlatforms && <ColumnTitle>{t("shell.nav.core")}</ColumnTitle>}
      {items.map((i) => (
        <MenuLink key={i.href} item={i} label={i.label} on={model.active === i.href} badge={model.badgeOf(i)} close={close} />
      ))}
    </div>
  );
  // "Alles tonen" staat in elke lijst waar iets verborgen is, en in elke
  // lijst zodra het aan staat.
  const toggle = (g.hidden > 0 || model.showAll) && (
    <button
      type="button"
      onClick={() => model.setShowAll(!model.showAll)}
      className="mt-1 w-full rounded-md border-t border-slate-100 px-3 pt-2 pb-1 text-left text-xs text-slate-500 hover:text-slate-800 focus:outline-none focus-visible:ring-2 focus-visible:ring-brand-500 dark:border-slate-800 dark:hover:text-slate-200"
    >
      {model.showAll ? t("shell.showUsed") : t("shell.showAll", { count: g.hidden })}
    </button>
  );
  if (!withPlatforms) {
    return (
      <>
        {list}
        {toggle}
      </>
    );
  }
  const platformsItem = g.items.find((i) => i.href === platformsHref)!;
  return (
    <>
      <div className="flex gap-1.5">
        {list}
        <div className="min-w-52 border-l border-slate-100 pl-1.5 dark:border-slate-800">
          <ColumnTitle>{platformsItem.label}</ColumnTitle>
          {model.platforms.map(({ platform, badge }) => (
            <MenuLink
              key={platform.id}
              item={platform.items[0]}
              label={platform.label}
              on={model.activePlatform === platform.id}
              badge={badge}
              close={close}
            />
          ))}
          <MenuLink item={platformsItem} label={t("shell.nav.allPlatforms")} on={model.active === platformsHref && !model.activePlatform} close={close} />
        </div>
      </div>
      {toggle}
    </>
  );
}
