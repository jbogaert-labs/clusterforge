"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { Tabs } from "@/components/Tabs";
import { RowMenu } from "@/components/list/RowMenu";
import { NavBadge } from "@/components/shell/NavBadge";
import { sumBadges, useNavModel, type BadgeMap } from "@/components/shell/navModel";
import { pageTabs } from "@/lib/nav";
import { usePluginOff } from "@/lib/plugins";
import { tr } from "@/lib/tr";

// SectionTabs zet één rij tabbladen bovenaan de pagina, uit lib/nav, zodat
// het menu en de tabbladen altijd overeenkomen. Wat je minder vaak nodig
// hebt, staat achter "Meer ▾"; het tabblad dat open is, staat altijd in de
// rij. Een platform (Proxmox, OPNsense, …) krijgt erboven een kruimelpad
// naar Platformen. De naam van het platform is een keuzemenu naar de andere
// platformen in gebruik, zoals de rij platformen vroeger: van Proxmox naar
// OPNsense in één klik, zonder het menu Infrastructuur. De tellers van het
// menu staan ook op de tabbladen, en die van de tabbladen achter Meer samen
// op de knop Meer: anders zie je een melding daar pas als je Meer opent.
export function SectionTabs({ pathname, isAdmin, badges }: { pathname: string; isAdmin: boolean; badges?: BadgeMap }) {
  const router = useRouter();
  const pluginOff = usePluginOff();
  const { platforms } = useNavModel(pathname, isAdmin);
  const s = pageTabs(pathname, isAdmin);
  if (!s) return null;
  const tabs = s.tabs.filter((t) => t.href === s.active || !pluginOff(t.href));
  const row = tabs.filter((t) => !t.more || t.href === s.active);
  const more = tabs.filter((t) => t.more && t.href !== s.active);
  const moreBadge = sumBadges(more.map((t) => badges?.[t.href]));
  const others = s.platform ? platforms.filter((p) => p.platform.id !== s.platform!.id) : [];
  return (
    <div className="mb-6 print:hidden">
      {s.platform && (
        <div className="mb-2 text-sm text-slate-500">
          <Link href="/platformen" className="hover:underline">
            {tr("nav.Platformen")}
          </Link>
          <span aria-hidden> › </span>
          {others.length > 0 ? (
            <RowMenu
              label={tr("nav.Platformen")}
              title={tr("nav.Platformen")}
              buttonLabel={tr("c.shell.sectiontabs.ander_platform", { label: s.platform.label })}
              trigger={
                <>
                  {s.platform.label}{" "}
                  <span aria-hidden className="text-[10px]">
                    ▾
                  </span>
                </>
              }
              buttonClassName="rounded px-1 font-medium text-slate-700 hover:bg-slate-100 focus-visible:outline-2 focus-visible:outline-brand-500 dark:text-slate-300 dark:hover:bg-slate-800"
              items={[
                ...others.map((p) => ({ label: p.platform.label, href: p.platform.items[0].href })),
                "-",
                { label: tr("shell.nav.allPlatforms"), href: "/platformen" },
              ]}
            />
          ) : (
            <span className="text-slate-700 dark:text-slate-300">{s.platform.label}</span>
          )}
        </div>
      )}
      <div className="flex items-end">
        <Tabs
          className="min-w-0 flex-1"
          tabs={row.map((t) => ({
            key: t.href,
            label: badges?.[t.href]?.count ? (
              <span className="inline-flex items-center gap-1.5">
                {t.label}
                <NavBadge badge={badges[t.href]} />
              </span>
            ) : (
              t.label
            ),
          }))}
          value={s.active}
          onChange={(k) => router.push(k)}
          label={tr("c.shell.sectiontabs.onderdelen_van", { label: s.label })}
        />
        {more.length > 0 && (
          <div className="flex shrink-0 border-b border-slate-200 dark:border-slate-800">
            <RowMenu
              label={s.label}
              title={tr("c.shell.sectiontabs.meer_van", { label: s.label })}
              buttonLabel={tr("c.shell.sectiontabs.meer_van", { label: s.label })}
              trigger={
                <span className="inline-flex items-center gap-1.5">
                  <span>
                    {tr("c.shell.sectiontabs.meer")}{" "}
                    <span aria-hidden className="text-[10px]">
                      ▾
                    </span>
                  </span>
                  <NavBadge badge={moreBadge} />
                </span>
              }
              buttonClassName="-mb-px shrink-0 border-b-2 border-transparent px-3 py-2 text-sm font-medium whitespace-nowrap text-slate-500 hover:border-slate-300 hover:text-slate-800 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-brand-500 dark:text-slate-400 dark:hover:border-slate-600 dark:hover:text-slate-200"
              items={more.map((t) => ({ label: t.label, href: t.href, count: badges?.[t.href]?.count }))}
            />
          </div>
        )}
      </div>
    </div>
  );
}
