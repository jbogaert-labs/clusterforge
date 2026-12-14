"use client";

import { TileButton, TileReset, useTile } from "@/components/Tiles";
import { explainError } from "@/lib/explainError";
import { glossary } from "@/lib/help";
import type {
  ButtonHTMLAttributes,
  InputHTMLAttributes,
  LabelHTMLAttributes,
  ReactNode,
  Ref,
  SelectHTMLAttributes,
  TextareaHTMLAttributes,
} from "react";
import { tr } from "@/lib/tr";

export function cx(...parts: (string | false | null | undefined)[]) {
  return parts.filter(Boolean).join(" ");
}

export function Button({
  variant = "primary",
  className,
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { ref?: Ref<HTMLButtonElement>; variant?: "primary" | "secondary" | "secondary-danger" | "ghost" | "danger" }) {
  return (
    <button
      className={cx(
        "inline-flex items-center justify-center rounded-md px-3.5 py-2 text-sm font-medium transition focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand-500 disabled:cursor-not-allowed disabled:opacity-60",
        variant === "primary" && "bg-brand-600 text-white hover:bg-brand-700",
        variant === "secondary" &&
          "border border-slate-300 bg-white text-slate-800 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100 dark:hover:bg-slate-800",
        variant === "secondary-danger" &&
          "border border-slate-300 bg-white text-red-700 hover:bg-red-50 dark:border-slate-700 dark:bg-slate-900 dark:text-red-300 dark:hover:bg-slate-800",
        variant === "ghost" && "text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800",
        variant === "danger" && "bg-red-600 text-white hover:bg-red-700",
        className,
      )}
      {...props}
    />
  );
}

export function Input({ className, ...props }: InputHTMLAttributes<HTMLInputElement>) {
  return (
    <input
      className={cx(
        "block w-full rounded-md border border-slate-300 bg-white px-3 py-2 text-sm shadow-xs placeholder:text-slate-400 focus:border-brand-500 focus:outline-none focus:ring-2 focus:ring-brand-500/30 dark:border-slate-700 dark:bg-slate-900",
        className,
      )}
      {...props}
    />
  );
}

export function Label(props: LabelHTMLAttributes<HTMLLabelElement>) {
  return <label className="mb-1 block text-sm font-medium text-slate-700 dark:text-slate-300" {...props} />;
}

export function Card({
  title,
  children,
  className,
  summary,
}: {
  title?: ReactNode;
  children: ReactNode;
  className?: string;
  // summary is wat een gesloten venster toont in plaats van het begin van de
  // kaart (fase 30); open of buiten een venster telt alleen children.
  summary?: ReactNode;
}) {
  const tile = useTile();
  if (tile) {
    // In een venster geeft het venster de rand; de kaart zet de openknop naast
    // haar titel. Kaarten binnen deze kaart zijn gewone kaarten.
    const short = summary !== undefined && !tile.open;
    return (
      <section className={className}>
        <h2 className="mb-3 flex items-start gap-2 text-base font-semibold">
          <span className="min-w-0 flex-1">{title}</span>
          <TileButton />
        </h2>
        <TileReset>
          {short && summary}
          <div className={short ? "hidden" : undefined}>{children}</div>
        </TileReset>
      </section>
    );
  }
  return (
    <section
      className={cx(
        "rounded-lg border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900",
        className,
      )}
    >
      {title && <h2 className="mb-4 text-base font-semibold">{title}</h2>}
      {children}
    </section>
  );
}

export function Alert({ kind = "error", children }: { kind?: "error" | "success" | "info"; children: ReactNode }) {
  // Een foutmelding in tekst krijgt eronder wat je kunt doen (fase 41).
  const help = kind === "error" && typeof children === "string" ? explainError(children) : null;
  if (help) {
    return (
      <div role="alert" className="space-y-1 rounded-md bg-red-50 px-3 py-2 text-sm text-red-800 dark:bg-red-950 dark:text-red-200">
        <p>{children}</p>
        <p className="text-xs text-red-900/80 dark:text-red-100/80">
          {help.uitleg} <strong>{tr("c.ui.wat_kun_je_doen")}</strong> {help.doen}
        </p>
      </div>
    );
  }
  return (
    <div
      role={kind === "error" ? "alert" : "status"}
      className={cx(
        "rounded-md px-3 py-2 text-sm",
        kind === "error" && "bg-red-50 text-red-800 dark:bg-red-950 dark:text-red-200",
        kind === "success" && "bg-emerald-50 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-200",
        kind === "info" && "bg-brand-50 text-brand-700 dark:bg-slate-800 dark:text-slate-200",
      )}
    >
      {children}
    </div>
  );
}

const fieldClass =
  "block rounded-md border border-slate-300 bg-white px-3 py-2 text-sm shadow-xs focus:border-brand-500 focus:outline-none focus:ring-2 focus:ring-brand-500/30 dark:border-slate-700 dark:bg-slate-900";

export function Select({ className, ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select className={cx(fieldClass, className ?? "w-full")} {...props} />;
}

export function Textarea({ className, ...props }: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea className={cx(fieldClass, "w-full placeholder:text-slate-400", className)} {...props} />;
}

export function Field({ label, htmlFor, hint, children }: { label: string; htmlFor: string; hint?: string; children: ReactNode }) {
  return (
    <div>
      <Label htmlFor={htmlFor}>{label}</Label>
      {children}
      {hint && <p className="mt-1 text-xs text-slate-500">{hint}</p>}
    </div>
  );
}

type Tone = "slate" | "green" | "amber" | "red" | "blue";

const tones: Record<Tone, string> = {
  slate: "bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300",
  green: "bg-emerald-50 text-emerald-700 dark:bg-emerald-950 dark:text-emerald-300",
  amber: "bg-amber-50 text-amber-800 dark:bg-amber-950 dark:text-amber-300",
  red: "bg-red-50 text-red-700 dark:bg-red-950 dark:text-red-300",
  blue: "bg-brand-50 text-brand-700 dark:bg-slate-800 dark:text-sky-300",
};

export function Badge({ tone = "slate", children }: { tone?: Tone; children: ReactNode }) {
  // Een label dat een vakterm is (VIP, Drift, ...), toont de uitleg uit de
  // woordenlijst als je erover gaat (fase 41).
  const term = typeof children === "string" ? glossary[children.toLowerCase()] : undefined;
  return (
    <span
      title={term ? `${term.term}: ${term.uitleg}` : undefined}
      className={cx("inline-flex items-center rounded px-1.5 py-0.5 text-xs font-medium whitespace-nowrap", term && "cursor-help", tones[tone])}
    >
      {children}
    </span>
  );
}

export function PageHeader({ title, description, actions }: { title: ReactNode; description?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-4">
      <div className="min-w-0">
        <h1 className="text-2xl font-semibold tracking-tight break-words">{title}</h1>
        {description && <div className="mt-1 text-sm text-slate-600 dark:text-slate-400">{description}</div>}
      </div>
      {actions && <div className="flex min-w-0 flex-wrap gap-2">{actions}</div>}
    </div>
  );
}
