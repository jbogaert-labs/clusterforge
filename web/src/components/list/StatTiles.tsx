import Link from "next/link";
import type { ReactNode } from "react";
import { cx } from "@/components/ui";

export type StatTone = "red" | "amber" | "green";

const toneClass: Record<StatTone, string> = {
  red: "text-red-700 dark:text-red-400",
  amber: "text-amber-700 dark:text-amber-300",
  green: "text-green-700 dark:text-green-400",
};

// StatTile is een tegel bovenaan een lijst: een getal met een label, zoals
// in media. Met href is de tegel een link (bijvoorbeeld naar een filter).
export function StatTile({ label, value, tone, hint, href }: { label: string; value: ReactNode; tone?: StatTone; hint?: ReactNode; href?: string }) {
  const body = (
    <>
      <div className="text-xs font-medium text-slate-500">{label}</div>
      <div className={cx("mt-1 text-2xl font-semibold tabular-nums", tone && toneClass[tone])}>{value}</div>
      {hint && <div className="mt-0.5 text-xs text-slate-500">{hint}</div>}
    </>
  );
  const cls = "block rounded-lg border border-slate-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900";
  return href ? (
    <Link href={href} className={cx(cls, "hover:border-brand-500 dark:hover:border-sky-400")}>
      {body}
    </Link>
  ) : (
    <div className={cls}>{body}</div>
  );
}

// StatTiles zet de tegels naast elkaar: vier op een breed scherm, twee op
// een smal.
export function StatTiles({ children }: { children: ReactNode }) {
  return <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">{children}</div>;
}
