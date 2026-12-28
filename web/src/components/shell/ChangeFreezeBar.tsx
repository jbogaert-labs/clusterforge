"use client";

import Link from "next/link";
import { changeFreezePath, moment, until, useChangeFreeze } from "@/lib/changeFreeze";
import { tr } from "@/lib/tr";

// ChangeFreezeBar says on every page that a change freeze is on, so nobody
// wonders why an automatic update or a planned test did not run. It shows
// nothing while the plugin is off.
export function ChangeFreezeBar({ pathname }: { pathname: string }) {
  const f = useChangeFreeze().data?.active;
  if (!f) return null;
  return (
    <div
      role="status"
      className="flex flex-wrap items-center justify-center gap-x-3 gap-y-0.5 bg-amber-100 px-4 py-1.5 text-center text-sm text-amber-950 print:hidden dark:bg-amber-950 dark:text-amber-100"
    >
      <span>
        {tr("c.shell.changefreezebar.aan_tot", { until: moment(until(f)) })}
        {f.reason && ` (${f.reason})`}
      </span>
      {pathname !== changeFreezePath && (
        <Link href={changeFreezePath} className="font-medium underline">
          {tr("c.shell.changefreezebar.bekijken")}
        </Link>
      )}
    </div>
  );
}
