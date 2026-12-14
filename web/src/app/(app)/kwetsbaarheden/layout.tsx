"use client";

import { usePathname, useRouter } from "next/navigation";
import type { ReactNode } from "react";
import { Tabs } from "@/components/Tabs";
import { usePluginOff } from "@/lib/plugins";
import { tr } from "@/lib/tr";

// Kwetsbaarheden is één menu-item met tabbladen: pakketten (CVE's),
// verharding, netwerkscans, tools op de nodes, de eigen scopes en het rapport. Elk tabblad heeft een eigen adres, zodat
// een link of de terugknop op het juiste tabblad uitkomt.
const sections = [
  { key: "/kwetsbaarheden", label: tr("p.kwetsbaarheden.layout.pakketten") },
  { key: "/kwetsbaarheden/verharding", label: tr("common.verharding") },
  { key: "/kwetsbaarheden/baseline", label: "Baseline" },
  { key: "/kwetsbaarheden/updates", label: "Updates" },
  { key: "/kwetsbaarheden/ai", label: tr("p.kwetsbaarheden.layout.ai_advies") },
  { key: "/kwetsbaarheden/scans", label: "Scans" },
  { key: "/kwetsbaarheden/tools", label: "Tools" },
  { key: "/kwetsbaarheden/scopes", label: tr("p.kwetsbaarheden.layout.eigen_scopes") },
  { key: "/kwetsbaarheden/rapport", label: tr("p.kwetsbaarheden.layout.rapport") },
] as const;

type Section = (typeof sections)[number]["key"];

export default function SecurityLayout({ children }: { children: ReactNode }) {
  const pathname = usePathname().replace(/\/$/, "");
  const router = useRouter();
  const pluginOff = usePluginOff();
  const shown = sections.filter((s) => !pluginOff(s.key));
  const value = ([...sections].reverse().find((s) => pathname === s.key || pathname.startsWith(s.key + "/"))?.key ?? sections[0].key) as Section;
  return (
    <div className="space-y-6">
      <Tabs
        className="print:hidden"
        tabs={shown}
        value={value}
        onChange={(k) => router.push(k)}
        label={tr("p.kwetsbaarheden.layout.onderdelen_van_kwetsbaarheden")}
      />
      {children}
    </div>
  );
}
