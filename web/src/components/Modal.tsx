"use client";

import { useEffect, useRef, type ReactNode } from "react";

// The open dialogs, the newest last: Escape and Tab belong to that one only.
const open: HTMLElement[] = [];

const focusable =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), summary, [tabindex]:not([tabindex="-1"])';

// useDialogFocus keeps the keyboard inside an open dialog and gives the focus
// back to where it was when the dialog closes.
export function useDialogFocus(onClose: () => void) {
  const ref = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  useEffect(() => {
    close.current = onClose;
  }, [onClose]);
  useEffect(() => {
    const box = ref.current;
    if (!box) return;
    // A field with autoFocus already has it by now.
    const before = box.contains(document.activeElement) ? opener : (document.activeElement as HTMLElement | null);
    if (!box.contains(document.activeElement)) box.focus();
    open.push(box);
    const onKey = (e: KeyboardEvent) => {
      if (open.at(-1) !== box) return;
      if (e.key === "Escape") close.current();
      if (e.key !== "Tab") return;
      const items = [...box.querySelectorAll<HTMLElement>(focusable)].filter((x) => x.getClientRects().length > 0);
      const first = items[0] ?? box;
      const last = items.at(-1) ?? box;
      const at = document.activeElement;
      const outside = !box.contains(at) || at === box;
      if (e.shiftKey ? at === first || outside : at === last || !box.contains(at)) {
        e.preventDefault();
        (e.shiftKey ? last : first).focus();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      open.splice(open.indexOf(box), 1);
      if (before?.isConnected) before.focus();
    };
  }, []);
  return ref;
}

// The element that lost the focus last: a field with autoFocus takes the focus
// before useDialogFocus runs, and then this is the button that opened the dialog.
let opener: HTMLElement | null = null;
if (typeof document !== "undefined") {
  document.addEventListener("focusout", (e) => {
    opener = e.target as HTMLElement;
  });
}

// Modal is een eenvoudig dialoogvenster; Escape of een klik ernaast sluit het.
// Het neemt geen kleur of opmaak over van de plek waar het staat, zoals een
// rode melding.
export function Modal({
  title,
  onClose,
  children,
  wide = false,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
  wide?: boolean;
}) {
  const box = useDialogFocus(onClose);
  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/40 p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={box}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className={`max-h-full w-full ${wide ? "max-w-3xl" : "max-w-md"} overflow-y-auto rounded-lg outline-none bg-white p-5 text-left font-normal whitespace-normal text-slate-900 shadow-xl dark:bg-slate-900 dark:text-slate-100`}
      >
        <h2 className="mb-4 text-base font-semibold">{title}</h2>
        {children}
      </div>
    </div>
  );
}
