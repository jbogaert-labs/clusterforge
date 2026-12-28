"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useState, type ReactNode } from "react";
import { ConfirmHost } from "@/components/Confirm";
import { BrandLogo } from "@/components/shell/BrandLogo";
import { ChangeFreezeBar } from "@/components/shell/ChangeFreezeBar";
import { useBranding } from "@/lib/branding";
import { CommandPalette } from "@/components/shell/CommandPalette";
import { SectionTabs } from "@/components/shell/SectionTabs";
import {
  MenuIcon,
  MoonIcon,
  SearchIcon,
  SunIcon,
  SystemIcon,
} from "@/components/shell/icons";
import { Sidebar } from "@/components/shell/Sidebar";
import { LanguageToggle } from "@/components/shell/LanguageToggle";
import { AdminMenu, TopNav } from "@/components/shell/TopNav";
import { ToastHost } from "@/components/Toast";
import { PageHelpBox } from "@/components/help/PageHelpBox";
import { reopenHelp, useHelpClosed, useHelpOn } from "@/lib/helpPrefs";
import { Button } from "@/components/ui";
import { useAttentionBadges } from "@/lib/attention";
import { setupPending, useLogout, useRequireMe } from "@/lib/auth";
import { useLiveUpdates } from "@/lib/live";
import { titleFor } from "@/lib/nav";
import { useTheme, type Theme } from "@/lib/theme";
import {
  useReadOnly,
  useReloadOnStaleChunks,
  useServerUpdated,
} from "@/lib/version";
import { useAgentEndpoints } from "@/lib/agentEndpoints";
import { PluginOffNotice } from "@/components/settings/PluginsCard";
import { offPluginFor, usePlugins } from "@/lib/plugins";
import { useLocaleSync, useT, tr } from "@/lib/i18n";
import { fmtLocale } from "@/lib/tr";

const themeNext: Record<Theme, Theme> = {
  system: "light",
  light: "dark",
  dark: "system",
};
const themeIcon: Record<Theme, ReactNode> = {
  system: <SystemIcon />,
  light: <SunIcon />,
  dark: <MoonIcon />,
};

export default function AppLayout({ children }: { children: ReactNode }) {
  const me = useRequireMe();
  // Meertaligheid (13/12): de taal van deze gebruiker, ook voor het menu.
  useLocaleSync();
  const t = useT();
  const themeLabel: Record<Theme, string> = {
    system: t("shell.theme.system"),
    light: t("shell.theme.light"),
    dark: t("shell.theme.dark"),
  };
  // Na een reset gaat de gebruiker eerst naar /login om zijn account in te stellen.
  const ready = !!me.data && !setupPending(me.data);
  // Het adres voor agents, voor elk installcommando in de interface.
  useAgentEndpoints(ready);
  const logout = useLogout();
  const pathname = usePathname();
  // Een pagina van een uitgezette plugin toont alleen waar je hem aanzet.
  const offPlugin = offPluginFor(usePlugins(ready).data, pathname);
  useLiveUpdates(ready);
  const isAdmin = me.data?.user.role === "admin";
  // Het menu op mobiel hoort bij de pagina waar het openging: na een
  // navigatie is het vanzelf dicht.
  const [menuAt, setMenuAt] = useState<string | null>(null);
  const menuOpen = menuAt === pathname;
  const setMenuOpen = (o: boolean) => setMenuAt(o ? pathname : null);
  const [searchOpen, setSearchOpen] = useState(false);
  const [theme, setTheme] = useTheme();
  const hasLogo = !!useBranding().data?.logo;
  const [helpOn, setHelpOn] = useHelpOn();
  const helpClosedHere = useHelpClosed().includes(pathname);
  const badges = useAttentionBadges(ready);
  const updated = useServerUpdated(ready);
  const readOnly = useReadOnly(ready);
  useReloadOnStaleChunks();

  // De titel van het tabblad volgt de pagina (React zet <title> in <head>).
  const pageTitle = titleFor(pathname);
  const title = (
    <title>{pageTitle ? `${pageTitle} · ClusterForge` : "ClusterForge"}</title>
  );

  // Ctrl K of ⌘ K opent zoeken overal; / ook, behalve in een invoerveld.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const typing =
        e.target instanceof HTMLElement &&
        (e.target.isContentEditable ||
          /^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName));
      if ((e.key === "k" || e.key === "K") && (e.ctrlKey || e.metaKey)) {
        e.preventDefault();
        setSearchOpen((o) => !o);
      } else if (
        e.key === "/" &&
        !typing &&
        !e.ctrlKey &&
        !e.metaKey &&
        !e.altKey
      ) {
        e.preventDefault();
        setSearchOpen(true);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // Achter het open menu scrolt de pagina niet mee.
  useEffect(() => {
    document.body.style.overflow = menuOpen ? "hidden" : "";
    return () => {
      document.body.style.overflow = "";
    };
  }, [menuOpen]);

  if (!me.data || !ready) {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-3 text-sm text-slate-500">
        {title}
        {me.isError ? (
          <>
            <p>{t("shell.serverDown")}</p>
            <Button variant="secondary" onClick={() => void me.refetch()}>
              {t("shell.retry")}
            </Button>
          </>
        ) : (
          t("shell.loading")
        )}
      </div>
    );
  }

  const searchButton = (
    <button
      type="button"
      onClick={() => setSearchOpen(true)}
      aria-label={`${t("shell.search")} Ctrl K`}
      aria-keyshortcuts="Control+K"
      className="flex min-w-0 items-center gap-2 rounded-md p-1.5 text-sm text-slate-500 hover:bg-slate-100 sm:border sm:border-slate-300 sm:bg-white sm:px-3 sm:hover:border-slate-400 sm:hover:bg-white dark:hover:bg-slate-800 sm:dark:border-slate-700 sm:dark:bg-slate-900 sm:dark:hover:border-slate-500"
    >
      <SearchIcon />
      <span className="hidden truncate sm:inline lg:hidden xl:inline">
        {t("shell.search")}
      </span>
      <kbd className="ml-4 hidden rounded border border-slate-200 px-1 text-[10px] text-slate-500 dark:text-slate-400 sm:inline lg:hidden xl:inline dark:border-slate-700">
        Ctrl K
      </kbd>
    </button>
  );

  return (
    <div className="flex min-h-screen flex-col">
      {title}
      {/* Menu als lade op een smal scherm; op een groot scherm staat het in de bovenbalk. */}
      {menuOpen && (
        <div
          className="fixed inset-0 z-40 lg:hidden print:hidden"
          role="dialog"
          aria-modal="true"
          aria-label={t("shell.menu")}
        >
          <div
            className="absolute inset-0 bg-slate-900/40"
            onClick={() => setMenuOpen(false)}
          />
          <div className="absolute inset-y-0 left-0 flex w-72 max-w-[85vw] flex-col bg-white shadow-xl dark:bg-slate-900">
            <div className="flex items-center justify-between px-5 py-4">
              <span className="flex items-center gap-2 text-lg font-semibold tracking-tight">
                <BrandLogo className="h-7 max-w-24" />
                {tr("common.clusterforge")}
              </span>
              <button
                type="button"
                onClick={() => setMenuOpen(false)}
                aria-label={t("shell.closeMenu")}
                className="rounded p-1 text-xl leading-none text-slate-500"
              >
                ×
              </button>
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto">
              <Sidebar
                pathname={pathname}
                isAdmin={isAdmin}
                badges={badges}
                onNavigate={() => setMenuOpen(false)}
              />
            </div>
            <div className="flex items-center justify-between gap-2 border-t border-slate-200 px-5 py-3 dark:border-slate-800">
              <span className="truncate text-sm text-slate-600 dark:text-slate-400">
                {me.data.user.username}{" "}
                <span className="text-slate-500 dark:text-slate-400">
                  · {me.data.user.role}
                </span>
              </span>
              <Button variant="secondary" onClick={() => void logout()}>
                {t("shell.logout")}
              </Button>
            </div>
          </div>
        </div>
      )}

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="cf-topbar sticky top-0 z-30 flex items-center gap-2 border-b border-slate-200 bg-white/95 px-3 py-2.5 backdrop-blur sm:px-6 print:hidden dark:border-slate-800 dark:bg-slate-900/95">
          <button
            type="button"
            onClick={() => setMenuOpen(true)}
            aria-label={t("shell.openMenu")}
            className="relative rounded-md p-1.5 text-slate-600 hover:bg-slate-100 lg:hidden dark:text-slate-300 dark:hover:bg-slate-800"
          >
            <MenuIcon />
            {badges && Object.values(badges).some((b) => b.count > 0) && (
              <span
                className="absolute top-1 right-1 size-2 rounded-full bg-red-500"
                aria-label={tr("p.layout.meldingen")}
              />
            )}
          </button>
          <Link
            href="/"
            className="mr-2 flex shrink-0 items-center gap-2 font-semibold tracking-tight lg:text-lg"
          >
            <BrandLogo className="h-7 max-w-24" />
            {/* With a logo the name makes room for the menu on medium screens. */}
            <span className={hasLogo ? "lg:hidden 2xl:inline" : undefined}>
              {tr("common.clusterforge")}
            </span>
          </Link>
          <div className="hidden min-w-0 lg:block">
            <TopNav pathname={pathname} isAdmin={isAdmin} badges={badges} />
          </div>
          <div className="ml-auto flex min-w-0 items-center gap-2 sm:gap-3">
            {searchButton}
            <button
              type="button"
              onClick={() => {
                // Gesloten op deze pagina: eerst die uitleg terug.
                if (helpOn && helpClosedHere) reopenHelp(pathname);
                else {
                  if (!helpOn) reopenHelp(pathname);
                  setHelpOn(!helpOn);
                }
              }}
              title={
                helpOn && helpClosedHere
                  ? tr("p.layout.uitleg_bij_deze_pagina_tonen")
                  : helpOn
                    ? tr("p.layout.uitleg_op_elke_pagina_aan")
                    : tr("p.layout.uitleg_op_elke_pagina_uit")
              }
              aria-label={
                helpOn
                  ? tr("p.layout.uitleg_verbergen")
                  : tr("p.layout.uitleg_tonen")
              }
              aria-pressed={helpOn}
              className={`flex size-8 items-center justify-center rounded-full border text-sm font-bold ${
                helpOn
                  ? "border-brand-600 bg-brand-600 text-white hover:bg-brand-700"
                  : "border-slate-300 text-slate-500 hover:bg-slate-100 dark:border-slate-700 dark:hover:bg-slate-800"
              }`}
            >
              ?
            </button>
            <button
              type="button"
              onClick={() => setTheme(themeNext[theme])}
              title={themeLabel[theme]}
              aria-label={themeLabel[theme]}
              className="rounded-md p-1.5 text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800"
            >
              {themeIcon[theme]}
            </button>
            <LanguageToggle />
            <span className="hidden lg:block">
              <AdminMenu
                pathname={pathname}
                isAdmin={isAdmin}
                badges={badges}
              />
            </span>
            <Link
              href="/instellingen"
              className="hidden text-sm whitespace-nowrap text-slate-600 hover:underline xl:inline dark:text-slate-400"
            >
              {me.data.user.username}{" "}
              <span className="text-slate-500 dark:text-slate-400">
                · {me.data.user.role}
              </span>
            </Link>
            <span className="hidden sm:block">
              <Button variant="secondary" onClick={() => void logout()}>
                {t("shell.logout")}
              </Button>
            </span>
          </div>
        </header>
        {readOnly.readOnly && (
          <div
            role="alert"
            className="bg-amber-500 px-4 py-2 text-center text-sm font-medium text-slate-950 print:hidden"
          >
            {tr("p.layout.alleen_lezen_te_weinig_nodes")}
            {readOnly.since
              ? tr("common.f.sinds_haakjes", {
                  v: new Date(readOnly.since).toLocaleTimeString(fmtLocale(), {
                    hour: "2-digit",
                    minute: "2-digit",
                  }),
                })
              : ""}
            {tr("p.layout.je_kunt_alles_bekijken_wijzigen")}
          </div>
        )}
        <ChangeFreezeBar pathname={pathname} />
        {updated && (
          <div
            role="status"
            className="flex flex-wrap items-center justify-center gap-3 bg-brand-600 px-4 py-2 text-sm text-white print:hidden"
          >
            {tr("p.layout.clusterforge_is_bijgewerkt_vernieuw_de")}
            <button
              type="button"
              onClick={() => window.location.reload()}
              className="rounded bg-white/15 px-2.5 py-1 font-medium hover:bg-white/25"
            >
              {tr("common.vernieuwen")}
            </button>
          </div>
        )}
        {/* Zonder zijbalk krijgen tabellen de breedte van het scherm, tot
            7xl; de graaf van Afhankelijkheden de volle breedte en een pagina
            met vensters (fase 30) bijna. */}
        <main
          className={`cf-panel mx-auto w-full flex-1 px-4 py-6 sm:px-6 sm:py-8 has-[.cf-tilegrid]:max-w-[110rem] print:max-w-none print:p-0 ${
            pathname.startsWith("/afhankelijkheden")
              ? "max-w-[100rem]"
              : "max-w-7xl"
          }`}
        >
          <SectionTabs pathname={pathname} isAdmin={isAdmin} badges={badges} />
          <PageHelpBox pathname={pathname} />
          {offPlugin ? <PluginOffNotice plugin={offPlugin} isAdmin={isAdmin} /> : children}
        </main>
      </div>
      {searchOpen && (
        <CommandPalette
          onClose={() => setSearchOpen(false)}
          isAdmin={isAdmin}
        />
      )}
      <ConfirmHost />
      <ToastHost />
    </div>
  );
}
