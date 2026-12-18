import { cx } from "@/components/ui";
import type { Badge } from "@/components/shell/navModel";

// NavBadge is een teller in het menu, zoals open incidenten.
export function NavBadge({ badge }: { badge?: Badge }) {
  if (!badge || badge.count <= 0) return null;
  return (
    <span
      className={cx(
        "min-w-5 shrink-0 rounded-full px-1.5 text-center text-[11px] leading-5 font-semibold",
        badge.tone === "red" ? "bg-red-600 text-white" : "bg-amber-400 text-amber-950",
      )}
    >
      {badge.count > 99 ? "99+" : badge.count}
    </span>
  );
}
