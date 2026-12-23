"use client";

import { useEffect, useRef, useState, type ChangeEvent } from "react";
import { Alert, Button, Card, Input, Label } from "@/components/ui";
import {
  applyBranding,
  fetchPalette,
  logoURL,
  maxBytes,
  useBranding,
  useResetBranding,
  useSaveBranding,
  useUploadBranding,
  type BrandingPalette,
} from "@/lib/branding";
import { tr } from "@/lib/i18n";

// The colour of ClusterForge without a choice (brand 600), as the starting
// point of the colour picker.
const defaultAccent = "#0068b7";
const hexRe = /^#[0-9a-f]{6}$/;

// House style (admin): accent colour, logo and background, for everyone.
export function BrandingCard() {
  const { data } = useBranding();
  const save = useSaveBranding();
  const upload = useUploadBranding();
  const reset = useResetBranding();
  const [accent, setAccent] = useState<string | null>(null);
  const [preview, setPreview] = useState<BrandingPalette | null>(null);
  const [localErr, setLocalErr] = useState("");
  const shown = (accent ?? data?.accent ?? defaultAccent).toLowerCase();
  const dirty =
    accent !== null && accent.toLowerCase() !== (data?.accent ?? "");

  // Preview: the page shows the chosen colour at once, until it is saved or
  // the card is left.
  useEffect(() => {
    if (!dirty || !hexRe.test(shown)) return;
    let stop = false;
    const id = setTimeout(() => {
      fetchPalette(shown)
        .then((p) => {
          if (stop) return;
          setPreview(p);
          applyBranding(data ?? null, p);
        })
        .catch(() => undefined);
    }, 150);
    return () => {
      stop = true;
      clearTimeout(id);
    };
  }, [dirty, shown, data]);
  useEffect(
    () => () => {
      // Leaving without saving: back to what is stored.
      if (data) applyBranding(data);
    },
    [data],
  );

  const busy = save.isPending || upload.isPending || reset.isPending;
  const err = localErr || (save.error ?? upload.error ?? reset.error)?.message;

  const onFile =
    (part: "logo" | "background") => (e: ChangeEvent<HTMLInputElement>) => {
      const file = e.target.files?.[0];
      e.target.value = "";
      setLocalErr("");
      if (!file) return;
      if (file.size > maxBytes[part]) {
        setLocalErr(tr("branding.tooBig", { mb: maxBytes[part] >> 20 }));
        return;
      }
      upload.mutate({ part, file });
    };

  const done = () => {
    setAccent(null);
    setPreview(null);
  };

  return (
    <Card title={tr("branding.title")}>
      <div className="space-y-5 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("branding.intro")}
        </p>

        <section className="space-y-2">
          <Label htmlFor="brand-accent">{tr("branding.accent")}</Label>
          <div className="flex flex-wrap items-center gap-2">
            <input
              type="color"
              aria-label={tr("branding.accentPicker")}
              value={hexRe.test(shown) ? shown : defaultAccent}
              onChange={(e) => setAccent(e.target.value)}
              className="h-10 w-14 cursor-pointer rounded border border-slate-300 bg-white p-1 dark:border-slate-700 dark:bg-slate-900"
            />
            <div className="w-28">
              <Input
                id="brand-accent"
                value={shown}
                maxLength={7}
                spellCheck={false}
                onChange={(e) => setAccent(e.target.value.trim().toLowerCase())}
                className="font-mono"
                aria-invalid={!hexRe.test(shown)}
              />
            </div>
            <Button
              disabled={busy || !dirty || !hexRe.test(shown)}
              onClick={() =>
                save.mutate(
                  { accent: shown, background_on: !!data?.background_on },
                  { onSuccess: done },
                )
              }
            >
              {tr("branding.save")}
            </Button>
            {dirty && (
              <Button variant="ghost" disabled={busy} onClick={done}>
                {tr("branding.cancel")}
              </Button>
            )}
            {data?.accent && !dirty && (
              <Button
                variant="secondary"
                disabled={busy}
                onClick={() => reset.mutate("accent")}
              >
                {tr("branding.reset")}
              </Button>
            )}
          </div>
          {!hexRe.test(shown) && (
            <p className="text-red-600">{tr("branding.badColour")}</p>
          )}
          {(preview ?? data?.palette) && (
            <div className="flex flex-wrap items-center gap-3 text-xs text-slate-600 dark:text-slate-400">
              <span
                className="rounded px-2 py-1 font-medium"
                style={{
                  backgroundColor: (preview ?? data?.palette)!.accent,
                  color: (preview ?? data?.palette)!.on_accent,
                }}
              >
                {tr("branding.sampleButton")}
              </span>
              <span>{tr("branding.contrastNote")}</span>
            </div>
          )}
        </section>

        <section className="space-y-2">
          <Label htmlFor="brand-logo">{tr("branding.logo")}</Label>
          <div className="flex flex-wrap items-center gap-3">
            {logoURL(data) && (
              // eslint-disable-next-line @next/next/no-img-element -- static export, served by the server itself
              <img
                src={logoURL(data)!}
                alt={tr("branding.logoAlt")}
                className="h-10 w-auto max-w-40 rounded border border-slate-200 object-contain p-1 dark:border-slate-700"
              />
            )}
            <FilePick
              id="brand-logo"
              disabled={busy}
              onChange={onFile("logo")}
              label={
                data?.logo ? tr("branding.replace") : tr("branding.upload")
              }
            />
            {data?.logo && (
              <Button
                variant="secondary"
                disabled={busy}
                onClick={() => reset.mutate("logo")}
              >
                {tr("branding.remove")}
              </Button>
            )}
          </div>
          <p className="text-xs text-slate-500">{tr("branding.logoHint")}</p>
        </section>

        <section className="space-y-2">
          <Label htmlFor="brand-bg">{tr("branding.background")}</Label>
          <div className="flex flex-wrap items-center gap-3">
            <FilePick
              id="brand-bg"
              disabled={busy}
              onChange={onFile("background")}
              label={
                data?.background
                  ? tr("branding.replace")
                  : tr("branding.upload")
              }
            />
            {data?.background && (
              <>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={data.background_on}
                    disabled={busy}
                    onChange={(e) =>
                      save.mutate({
                        accent: data.accent ?? "",
                        background_on: e.target.checked,
                      })
                    }
                    className="size-4 accent-brand-600"
                  />
                  {tr("branding.backgroundOn")}
                </label>
                <Button
                  variant="secondary"
                  disabled={busy}
                  onClick={() => reset.mutate("background")}
                >
                  {tr("branding.remove")}
                </Button>
              </>
            )}
          </div>
          <p className="text-xs text-slate-500">
            {tr("branding.backgroundHint")}
          </p>
        </section>

        {err && <Alert>{err}</Alert>}
      </div>
    </Card>
  );
}

// FilePick is a button that opens the file chooser for PNG, JPEG or WebP.
function FilePick({
  id,
  label,
  disabled,
  onChange,
}: {
  id: string;
  label: string;
  disabled: boolean;
  onChange: (e: ChangeEvent<HTMLInputElement>) => void;
}) {
  const ref = useRef<HTMLInputElement>(null);
  return (
    <>
      <input
        ref={ref}
        id={id}
        type="file"
        accept="image/png,image/jpeg,image/webp"
        className="sr-only"
        disabled={disabled}
        onChange={onChange}
      />
      <Button
        variant="secondary"
        disabled={disabled}
        onClick={() => ref.current?.click()}
      >
        {label}
      </Button>
    </>
  );
}
