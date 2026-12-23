"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { api, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { brandKey } from "@/lib/themeBoot";

// The house style: accent colour, logo and background, the same for everyone.
// Without a choice nothing here changes the page.
export type Branding = components["schemas"]["Branding"];
export type BrandingPalette = components["schemas"]["BrandingPalette"];
export type BrandingPart = "accent" | "logo" | "background";

export const brandingKey = ["branding"];

export function useBranding() {
  return useQuery({
    queryKey: brandingKey,
    queryFn: async () => unwrap(await api.GET("/branding")),
    staleTime: 5 * 60_000,
  });
}

export function logoURL(b: Branding | undefined) {
  return b?.logo ? `/branding/logo?v=${encodeURIComponent(b.version)}` : null;
}

function backgroundURL(b: Branding) {
  return b.background && b.background_on ? `/branding/background?v=${encodeURIComponent(b.version)}` : null;
}

function vars(shades: Record<string, string>) {
  return Object.entries(shades)
    .filter(([k]) => k !== "selection")
    .map(([k, v]) => `--color-brand-${k}:${v};`)
    .join("");
}

// brandCSS gives the style rules for a palette: the brand shades per mode and
// the colours of a filled button. The values come from the server, which
// checks them, and are hex colours only.
export function brandCSS(p: BrandingPalette, bg: string | null) {
  const safe = (s: string) => (/^#[0-9a-f]{6}$/.test(s) ? s : "#000000");
  const clean = (m: Record<string, string>) => Object.fromEntries(Object.entries(m).map(([k, v]) => [k.replace(/[^0-9a-z]/g, ""), safe(v)]));
  const light = clean(p.light);
  const dark = clean(p.dark);
  const common = `--cf-accent:${safe(p.accent)};--cf-on-accent:${safe(p.on_accent)};--cf-accent-hover:${safe(p.accent_hover)};`;
  const bgVar = bg ? `--cf-bg:url("${bg.replace(/["\\]/g, "")}");` : "";
  return (
    `html[data-brand]{${common}${vars(light)}--cf-selection:${light.selection};${bgVar}}` +
    `@media screen{html[data-brand][data-theme="dark"]{${vars(dark)}--cf-selection:${dark.selection};}}` +
    `@media screen and (prefers-color-scheme: dark){html[data-brand]:not([data-theme="light"]){${vars(dark)}--cf-selection:${dark.selection};}}`
  );
}

function bgOnlyCSS(bg: string) {
  return `html[data-bg]{--cf-bg:url("${bg.replace(/["\\]/g, "")}");}`;
}

// applyBranding puts the house style on the page and keeps it in the browser,
// so that the next visit shows it before the first paint (see themeBoot.ts).
// palette overrides the saved accent, for the preview while choosing.
export function applyBranding(b: Branding | null, preview?: BrandingPalette | null) {
  const el = document.documentElement;
  const palette = preview !== undefined ? preview : (b?.palette ?? null);
  const bg = b ? backgroundURL(b) : null;
  let css = "";
  if (palette) css = brandCSS(palette, bg);
  else if (bg) css = bgOnlyCSS(bg);
  let style = document.getElementById("cf-brand");
  if (!css) {
    style?.remove();
  } else {
    if (!style) {
      style = document.createElement("style");
      style.id = "cf-brand";
      document.head.appendChild(style);
    }
    style.textContent = css;
  }
  el.toggleAttribute("data-brand", !!palette);
  el.toggleAttribute("data-bg", !!bg);
  if (preview !== undefined) return;
  try {
    if (css) localStorage.setItem(brandKey, JSON.stringify({ css, brand: !!palette, bg: !!bg }));
    else localStorage.removeItem(brandKey);
  } catch {
    // private window: shown, just not before the first paint next time
  }
}

// useApplyBranding keeps the page in step with the house style.
export function useApplyBranding() {
  const { data } = useBranding();
  useEffect(() => {
    if (data) applyBranding(data);
  }, [data]);
}

export function useSaveBranding() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: { accent: string; background_on: boolean }) => unwrap(await api.PUT("/branding", { body: b })),
    onSuccess: (d) => qc.setQueryData(brandingKey, d),
  });
}

export function useUploadBranding() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ part, file }: { part: "logo" | "background"; file: Blob }) =>
      unwrap(
        await api.PUT("/branding/{part}", {
          params: { path: { part } },
          body: file as unknown as string,
          bodySerializer: (b: unknown) => b as Blob,
          headers: { "Content-Type": "application/octet-stream" },
        }),
      ),
    onSuccess: (d) => qc.setQueryData(brandingKey, d),
  });
}

export function useResetBranding() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (part: BrandingPart) => unwrap(await api.DELETE("/branding/{part}", { params: { path: { part } } })),
    onSuccess: (d) => qc.setQueryData(brandingKey, d),
  });
}

export async function fetchPalette(accent: string) {
  return unwrap(await api.GET("/branding/palette", { params: { query: { accent } } }));
}

// The sizes the server accepts, to say so before uploading.
export const maxBytes = { logo: 1 << 20, background: 5 << 20 } as const;
