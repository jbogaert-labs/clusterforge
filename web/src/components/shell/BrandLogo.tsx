"use client";

import { logoURL, useBranding } from "@/lib/branding";

// BrandLogo shows the logo of the house style, or nothing without one. The
// name of the product stays next to it, so the image is decoration.
export function BrandLogo({ className = "" }: { className?: string }) {
  const { data } = useBranding();
  const src = logoURL(data);
  if (!src) return null;
  // eslint-disable-next-line @next/next/no-img-element -- static export, served by the server itself
  return <img src={src} alt="" className={`w-auto object-contain ${className}`} />;
}
