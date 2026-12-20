"use client";

import Link from "next/link";
import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { cx } from "@/components/ui";
import { tr } from "@/lib/tr";

export type RowMenuItem =
  | { label: string; href: string; count?: number; hidden?: boolean }
  | { label: string; onSelect: () => void; danger?: boolean; hidden?: boolean }
  | "-";

// RowMenu is het doorklikmenu (⋯) achter een rij, zoals in Zabbix: de
// pagina's en acties van dat ene object, één klik ver. Het menu staat vast
// in beeld (position: fixed), zodat een tabel die horizontaal schuift het
// niet afknipt. Dicht met Escape, een klik ernaast, scrollen of een keuze.
// trigger vervangt de ⋯ door een eigen knoptekst, zoals "Meer ▾" naast
// tabbladen; buttonLabel is dan de naam van de knop voor schermlezers.
export function RowMenu({
  label,
  title,
  items,
  trigger,
  buttonLabel,
  buttonClassName,
}: {
  label: string;
  title?: string;
  items: RowMenuItem[];
  trigger?: ReactNode;
  buttonLabel?: string;
  buttonClassName?: string;
}) {
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; right: number; up: boolean } | null>(null);
  const open = pos !== null;

  // Scheidingen aan het begin, op het einde of dubbel vallen weg.
  const shown = items.filter((i) => i === "-" || !i.hidden);
  const clean = shown.filter((i, n) => i !== "-" || (n > 0 && n < shown.length - 1 && shown[n - 1] !== "-"));

  const place = () => {
    const r = button.current?.getBoundingClientRect();
    if (!r) return;
    setPos({ top: r.bottom + 4, right: Math.max(8, window.innerWidth - r.right), up: false });
  };
  const close = (focus = false) => {
    setPos(null);
    if (focus) button.current?.focus();
  };

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node;
      if (!panel.current?.contains(t) && !button.current?.contains(t)) setPos(null);
    };
    const onScroll = () => setPos(null);
    document.addEventListener("mousedown", onDown);
    window.addEventListener("scroll", onScroll, true);
    window.addEventListener("resize", onScroll);
    return () => {
      document.removeEventListener("mousedown", onDown);
      window.removeEventListener("scroll", onScroll, true);
      window.removeEventListener("resize", onScroll);
    };
  }, [open]);

  // Past het menu er onder de knop niet meer op, dan klapt het naar boven
  // open (gemeten voor het getekend wordt, dus zonder te verspringen).
  useLayoutEffect(() => {
    if (!pos || pos.up) return;
    const h = panel.current?.offsetHeight ?? 0;
    const r = button.current?.getBoundingClientRect();
    if (r && pos.top + h > window.innerHeight - 8 && r.top - 4 - h > 8) setPos({ ...pos, top: r.top - 4, up: true });
  }, [pos]);

  // Bij openen met het toetsenbord: de eerste keuze krijgt de focus.
  const focusFirst = useRef(false);
  useLayoutEffect(() => {
    if (open && focusFirst.current) {
      focusFirst.current = false;
      panel.current?.querySelector<HTMLElement>("a,button")?.focus();
    }
  }, [open]);

  const onPanelKey = (e: KeyboardEvent) => {
    const l = Array.from(panel.current?.querySelectorAll<HTMLElement>("a,button") ?? []);
    const i = l.indexOf(document.activeElement as HTMLElement);
    const go = (n: number) => {
      e.preventDefault();
      l[(n + l.length) % l.length]?.focus();
    };
    if (e.key === "Escape") {
      e.preventDefault();
      close(true);
    } else if (e.key === "ArrowDown") go(i + 1);
    else if (e.key === "ArrowUp") go(i - 1);
    else if (e.key === "Home") go(0);
    else if (e.key === "End") go(-1);
    else if (e.key === "Tab") close();
  };

  const itemClass =
    "flex w-full items-center justify-between gap-6 rounded-md px-3 py-1.5 text-left text-sm whitespace-nowrap focus:outline-none focus-visible:ring-2 focus-visible:ring-brand-500";

  return (
    <>
      <button
        ref={button}
        type="button"
        aria-label={buttonLabel ?? tr("c.list.rowmenu.acties_voor", { name: label })}
        title={trigger ? undefined : tr("c.list.rowmenu.acties_voor", { name: label })}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => (open ? close() : place())}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" || ((e.key === "Enter" || e.key === " ") && !open)) {
            e.preventDefault();
            focusFirst.current = true;
            place();
          }
        }}
        className={
          buttonClassName ??
          cx(
            "rounded-md px-2 py-0.5 text-base leading-none text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:hover:bg-slate-800 dark:hover:text-slate-200",
            open && "bg-slate-100 text-slate-800 dark:bg-slate-800 dark:text-slate-200",
          )
        }
      >
        {trigger ?? <span aria-hidden>⋯</span>}
      </button>
      {open && (
        <div
          ref={panel}
          id={id}
          role="menu"
          aria-label={label}
          onKeyDown={onPanelKey}
          style={{ top: pos.top, right: pos.right, transform: pos.up ? "translateY(-100%)" : undefined }}
          className="fixed z-50 max-h-[80vh] min-w-52 overflow-y-auto rounded-lg border border-slate-200 bg-white p-1.5 text-slate-700 shadow-lg dark:border-slate-700 dark:bg-slate-900 dark:text-slate-300"
        >
          <div className="truncate px-3 pt-1 pb-1 text-[11px] font-semibold tracking-wide text-slate-500 dark:text-slate-400 uppercase">{title ?? label}</div>
          {clean.map((i, n) =>
            i === "-" ? (
              <div key={`sep${n}`} role="separator" className="my-1 border-t border-slate-100 dark:border-slate-800" />
            ) : "href" in i ? (
              <Link
                key={i.href + i.label}
                href={i.href}
                role="menuitem"
                onClick={() => close()}
                className={cx(itemClass, "hover:bg-slate-100 focus:bg-slate-100 dark:hover:bg-slate-800 dark:focus:bg-slate-800")}
              >
                <span>{i.label}</span>
                {!!i.count && <span className="text-xs text-slate-500 dark:text-slate-400 tabular-nums">{i.count}</span>}
              </Link>
            ) : (
              <button
                key={i.label}
                type="button"
                role="menuitem"
                onClick={() => {
                  close();
                  i.onSelect();
                }}
                className={cx(
                  itemClass,
                  i.danger
                    ? "text-red-700 hover:bg-red-50 focus:bg-red-50 dark:text-red-400 dark:hover:bg-red-950/40 dark:focus:bg-red-950/40"
                    : "hover:bg-slate-100 focus:bg-slate-100 dark:hover:bg-slate-800 dark:focus:bg-slate-800",
                )}
              >
                {i.label}
              </button>
            ),
          )}
        </div>
      )}
    </>
  );
}
