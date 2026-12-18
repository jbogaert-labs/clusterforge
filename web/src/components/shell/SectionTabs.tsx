"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { Tabs } from "@/components/Tabs";
import { RowMenu } from "@/components/list/RowMenu";
import { pageTabs } from "@/lib/nav";
import { usePluginOff } from "@/lib/plugins";
import { tr } from "@/lib/tr";

// SectionTabs zet één rij tabbladen bovenaan de pagina, uit lib/nav, zodat
// het menu en de tabbladen altijd overeenkomen. Wat je minder vaak nodig
// hebt, staat achter "Meer ▾"; het tabblad dat open is, staat altijd in de
// rij. Een platform (Proxmox, OPNsense, …) krijgt erboven een kruimelpad
// naar Platformen; de platformen zelf staan in het menu Infrastructuur.
export function SectionTabs({ pathname, isAdmin }: { pathname: string; isAdmin: boolean }) {
  const router = useRouter();
  const pluginOff = usePluginOff();
  const s = pageTabs(pathname, isAdmin);
  if (!s) return null;
  const tabs = s.tabs.filter((t) => t.href === s.active || !pluginOff(t.href));
  const row = tabs.filter((t) => !t.more || t.href === s.active);
  const more = tabs.filter((t) => t.more && t.href !== s.active);
  return (
    <div className="mb-6 print:hidden">
      {s.platform && (
        <div className="mb-2 text-sm text-slate-500">
          <Link href="/platformen" className="hover:underline">
            {tr("nav.Platformen")}
          </Link>
          <span aria-hidden> › </span>
          <span className="text-slate-700 dark:text-slate-300">{s.platform.label}</span>
        </div>
      )}
      <div className="flex items-end">
        <Tabs
          className="min-w-0 flex-1"
          tabs={row.map((t) => ({ key: t.href, label: t.label }))}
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
                <>
                  {tr("c.shell.sectiontabs.meer")}{" "}
                  <span aria-hidden className="text-[10px]">
                    ▾
                  </span>
                </>
              }
              buttonClassName="-mb-px shrink-0 border-b-2 border-transparent px-3 py-2 text-sm font-medium whitespace-nowrap text-slate-500 hover:border-slate-300 hover:text-slate-800 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-brand-500 dark:text-slate-400 dark:hover:border-slate-600 dark:hover:text-slate-200"
              items={more.map((t) => ({ label: t.label, href: t.href }))}
            />
          </div>
        )}
      </div>
    </div>
  );
}
